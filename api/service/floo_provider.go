package service

import (
	"github.com/53AI/53AIHub/common/utils/floo"
	"github.com/53AI/53AIHub/model"
)

// FlooService exposes Floo (https://getfloo.com) as a provider, following the
// same pattern as AI53Service and AppBuilderService. Floo is not a bot
// platform: it is a remote MCP server (Streamable HTTP at
// https://api.getfloo.com/mcp) that lets agents build and run production web
// apps with hosting, Postgres, auth, scheduled jobs and storage. The
// provider's AccessToken holds the user's Floo API key (the FLOO_KEY value),
// sent as a Bearer token. Docs: https://getfloo.com/docs/guides/mcp
type FlooService struct {
	Provider *model.Provider
}

func (a *FlooService) GetApiSdk() *floo.FlooApi {
	baseUrl := a.Provider.GetBaseURLByProviderType()
	return &floo.FlooApi{
		BaseUrl:   baseUrl,
		AuthToken: a.Provider.AccessToken,
	}
}

// GetAllTools lists the tools the Floo MCP server exposes, so a portal can
// surface Floo's app-building and app-running tools alongside the tools of
// the other platform integrations.
func (a *FlooService) GetAllTools() ([]floo.Tool, error) {
	api := a.GetApiSdk()
	return api.ListTools()
}

// CallTool invokes a Floo MCP tool by name, e.g. to create or deploy an app
// hosted on Floo.
func (a *FlooService) CallTool(name string, arguments map[string]interface{}) (*floo.CallToolResult, error) {
	api := a.GetApiSdk()
	return api.CallTool(name, arguments)
}
