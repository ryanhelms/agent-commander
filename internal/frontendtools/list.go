package frontendtools

import (
	"context"
	"encoding/json"
	"net/http"

	"agentcommander/internal/localapi"
)

// List reads the existing worker-scoped frontend tool listing. The caller
// supplies its already validated worker path; the service enforces authority.
// Listing alone does not announce frontend readiness.
func List(ctx context.Context, client *localapi.Client, workerPath string) (json.RawMessage, error) {
	return client.Do(ctx, http.MethodGet, workerPath+"/frontend-tools", nil)
}
