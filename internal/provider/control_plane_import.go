package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/popsink/terraform-provider-popsink/internal/client"
)

// importPair imports an object known by the UUID of its parent and by its own
// key within it: "<parent>/<key>" sets both attributes, and id to the pair.
func importPair(ctx context.Context, parent, key string, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parentID, value, found := strings.Cut(req.ID, "/")
	if !found || value == "" || !uuidPattern.MatchString(parentID) {
		resp.Diagnostics.AddError("Invalid Import ID", fmt.Sprintf("Expected \"<%s>/<%s>\", got %q.", parent, key, req.ID))
		return
	}
	if key == attrEmail {
		value = strings.ToLower(value) // as the configuration must spell it
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parentID+"/"+value)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(parent), parentID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(key), value)...)
}

// isStatus tells whether err is an answer of the API with that status.
func isStatus(err error, status int) bool {
	var apiErr *client.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == status
}
