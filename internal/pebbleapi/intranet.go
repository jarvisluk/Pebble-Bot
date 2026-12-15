package pebbleapi

import (
	"context"
	"net/http"
)

func (c *Client) ListIntranetServices(ctx context.Context, force bool) ([]byte, error) {
	if err := c.Check(CapIntranetRead, "list_intranet_services"); err != nil {
		return nil, err
	}
	path := "/api/intranet/services"
	if force {
		path += "?force=1"
	}
	return c.DoJSON(ctx, http.MethodGet, path, nil)
}
