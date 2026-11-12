package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

type configResource struct {
	client *client
}

type configModel struct {
	Config types.Dynamic `tfsdk:"config"`
}

func newConfigResource() resource.Resource {
	return &configResource{}
}

func (r *configResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_config"
}

func (r *configResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version: 2,
		Attributes: map[string]schema.Attribute{
			"config": schema.DynamicAttribute{Required: true},
		},
	}
}

func (r *configResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		1: {
			PriorSchema: &schema.Schema{
				Attributes: map[string]schema.Attribute{
					"config":  schema.StringAttribute{Required: true},
					"secrets": schema.StringAttribute{Optional: true, Sensitive: true},
				},
			},
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var prior struct {
					Config  string  `tfsdk:"config"`
					Secrets *string `tfsdk:"secrets"`
				}
				resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
				if resp.Diagnostics.HasError() {
					return
				}
				config := prior.Config
				var err error
				if prior.Secrets != nil {
					config, err = fillSecrets(config, *prior.Secrets)
				}
				var doc any
				if err == nil {
					doc, err = decodeJSON(config)
				}
				var v attr.Value
				if err == nil {
					v, err = fromJSONLike(doc, nil)
				}
				if err != nil {
					resp.Diagnostics.AddError("Upgrading Aperture config state", err.Error())
					return
				}
				resp.Diagnostics.Append(resp.State.Set(ctx, &configModel{Config: basetypes.NewDynamicValue(v)})...)
			},
		},
	}
}

func (r *configResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *configResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *configResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *configResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state configModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	live, _, err := r.client.getConfig(ctx)
	var doc, prior any
	if err == nil {
		doc, err = decodeJSON(live)
	}
	if err == nil {
		prior, err = toJSON(state.Config)
	}
	var value attr.Value
	if err == nil {
		value, err = fromJSONLike(restoreSecrets(doc, prior), state.Config)
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading Aperture config", err.Error())
		return
	}
	state.Config = basetypes.NewDynamicValue(value)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *configResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("Aperture config left in place", "Removed from state only; the gateway keeps its current config.")
}

func (r *configResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return
	}
	var model configModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config, err := configJSON(model.Config)
	if errors.Is(err, errUnknown) {
		return
	}
	var errs []string
	if err == nil {
		errs, err = r.client.validateConfig(ctx, config)
	}
	if err != nil {
		resp.Diagnostics.AddError("Validating Aperture config", err.Error())
		return
	}
	for _, e := range errs {
		resp.Diagnostics.AddAttributeError(path.Root("config"), "Invalid Aperture config", e)
	}
}

func (r *configResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var model configModel
	diags.Append(plan.Get(ctx, &model)...)
	if diags.HasError() {
		return
	}
	config, err := configJSON(model.Config)
	var etag string
	if err == nil {
		_, etag, err = r.client.getConfig(ctx)
	}
	if err == nil {
		err = r.client.putConfig(ctx, config, etag)
	}
	if err != nil {
		diags.AddError("Writing Aperture config", err.Error())
		return
	}
	diags.Append(state.Set(ctx, &model)...)
}

func configJSON(config types.Dynamic) (string, error) {
	v, err := toJSON(config)
	if err != nil {
		return "", err
	}
	if _, ok := v.(map[string]any); !ok {
		return "", fmt.Errorf("config must be an object, got %T", v)
	}
	b, err := json.Marshal(v)
	return string(b), err
}

func fillSecrets(config, secrets string) (string, error) {
	var doc, overlay map[string]any
	if err := json.Unmarshal([]byte(config), &doc); err != nil {
		return "", err
	}
	if err := json.Unmarshal([]byte(secrets), &overlay); err != nil {
		return "", err
	}
	if err := merge(doc, overlay, ""); err != nil {
		return "", err
	}
	b, err := json.Marshal(doc)
	return string(b), err
}

func merge(dst, src map[string]any, prefix string) error {
	for _, k := range slices.Sorted(maps.Keys(src)) {
		at := prefix + k
		switch v := src[k].(type) {
		case map[string]any:
			next, ok := dst[k].(map[string]any)
			if !ok {
				return fmt.Errorf("secrets path %s has no matching object in config", at)
			}
			if err := merge(next, v, at+"."); err != nil {
				return err
			}
		case string:
			dst[k] = v
		default:
			return fmt.Errorf("secrets value at %s must be a string or an object", at)
		}
	}
	return nil
}
