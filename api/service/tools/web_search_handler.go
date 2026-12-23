package tools

import (
	"context"
	"fmt"
	"strings"
)

// WebSearchHandler executes a query using the current Agent's configured search provider.
// The Relay layer injects this callback because API and model-native search both need
// request-scoped Agent/channel context that does not belong in the generic tools package.
type WebSearchHandler func(ctx context.Context, query string) (*ToolResult, error)

// WithWebSearchHandler adds a request-scoped web-search implementation to a tool context.
func WithWebSearchHandler(ctx context.Context, handler WebSearchHandler) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, WebSearchHandlerKey, handler)
}

func executeWebSearch(ctx context.Context, args map[string]interface{}) (*ToolResult, error) {
	query, ok := args["query"].(string)
	if !ok {
		return nil, fmt.Errorf("missing query argument")
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("query argument must not be blank")
	}

	handler, ok := ctx.Value(WebSearchHandlerKey).(WebSearchHandler)
	if !ok || handler == nil {
		return nil, fmt.Errorf("web search handler is not configured for this agent execution")
	}
	return handler(ctx, query)
}
