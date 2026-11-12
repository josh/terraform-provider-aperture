package main

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type apertureProvider struct{}

type providerModel struct {
	BaseURL types.String `tfsdk:"base_url"`
}

func newProvider() provider.Provider {
	return &apertureProvider{}
}

func (p *apertureProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "aperture"
}

func (p *apertureProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"base_url": schema.StringAttribute{Required: true},
		},
	}
}

func (p *apertureProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.ResourceData = &client{baseURL: strings.TrimSuffix(config.BaseURL.ValueString(), "/")}
}

func (p *apertureProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}

func (p *apertureProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{newConfigResource}
}
