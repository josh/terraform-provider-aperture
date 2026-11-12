package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type configResource struct {
	client *client
}

type configModel struct {
	Config  jsontypes.Normalized `tfsdk:"config"`
	Secrets jsontypes.Normalized `tfsdk:"secrets"`
}

func newConfigResource() resource.Resource {
	return &configResource{}
}

func (r *configResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_config"
}

func (r *configResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version: 1,
		Attributes: map[string]schema.Attribute{
			"config":  schema.StringAttribute{Required: true, CustomType: jsontypes.NormalizedType{}},
			"secrets": schema.StringAttribute{Optional: true, Sensitive: true, CustomType: jsontypes.NormalizedType{}},
		},
	}
}

func (r *configResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema: &schema.Schema{
				Attributes: map[string]schema.Attribute{
					"config":  schema.StringAttribute{Required: true, CustomType: jsontypes.NormalizedType{}},
					"secrets": schema.MapAttribute{Optional: true, Sensitive: true, ElementType: types.StringType},
				},
			},
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var config jsontypes.Normalized
				resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("config"), &config)...)
				resp.Diagnostics.Append(resp.State.Set(ctx, &configModel{Config: config, Secrets: jsontypes.NewNormalizedNull()})...)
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
	if err == nil && !state.Secrets.IsNull() {
		live, err = maskSecrets(live, state.Secrets.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Reading Aperture config", err.Error())
		return
	}
	state.Config = jsontypes.NewNormalizedValue(live)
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
	if resp.Diagnostics.HasError() || model.Config.IsUnknown() || model.Secrets.IsUnknown() {
		return
	}
	config := model.Config.ValueString()
	var err error
	if !model.Secrets.IsNull() {
		config, err = fillSecrets(config, model.Secrets.ValueString())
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
	config := model.Config.ValueString()
	var err error
	if !model.Secrets.IsNull() {
		config, err = fillSecrets(config, model.Secrets.ValueString())
	}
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

func maskSecrets(live, secrets string) (string, error) {
	var doc, overlay map[string]any
	if err := json.Unmarshal([]byte(live), &doc); err != nil {
		return "", err
	}
	if err := json.Unmarshal([]byte(secrets), &overlay); err != nil {
		return "", err
	}
	mask(doc, overlay)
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

func mask(live, secrets map[string]any) {
	for k, v := range secrets {
		if sub, ok := v.(map[string]any); ok {
			if next, ok := live[k].(map[string]any); ok {
				mask(next, sub)
			}
			continue
		}
		stored, _ := live[k].(string)
		secret, _ := v.(string)
		if previewMatches(stored, secret) {
			delete(live, k)
		}
	}
}

func previewMatches(keyid, secret string) bool {
	if !strings.HasPrefix(keyid, "keyid:") {
		return keyid == secret
	}
	head, tail, ok := strings.Cut(keyid[strings.LastIndex(keyid, ":")+1:], "..")
	return ok && strings.HasPrefix(secret, head) && strings.HasSuffix(secret, tail)
}
