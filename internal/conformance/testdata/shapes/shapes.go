// Package shapes carries one example of each call shape the real tree uses.
// It is test input for the inventory, never built into the binary.
package shapes

import (
	"context"
	"fmt"
)

type client struct{}

func (c *client) JSON(ctx context.Context, path string, q any, out any) error    { return nil }
func (c *client) JSONRaw(ctx context.Context, path string, q any, out any) error { return nil }
func (c *client) Stream(ctx context.Context, path string, q any, d string, n int64) error {
	return nil
}

// Base is the cross-package helper shape: a Sprintf'd constant prefix. The
// real one is internal/bitbucket.Base.
func Base(project, repo string) string {
	return fmt.Sprintf("/rest/api/1.0/projects/%s/repos/%s", project, repo)
}

type attachment struct{ ContentPath string }

func calls(ctx context.Context, c *client, key, id string, at attachment) {
	// Shape 1: literal plus concatenation.
	_ = c.JSON(ctx, "/rest/api/2/issue/"+key+"/comment", nil, nil)

	// Shape 2a: helper call inline.
	_ = c.JSONRaw(ctx, Base("P", "r")+"/pull-requests", nil, nil)

	// Shape 2b: helper result bound to a local first, then concatenated.
	base := Base("P", "r")
	_ = c.JSONRaw(ctx, base+"/pull-requests/"+id+"/diff", nil, nil)

	// Shape 3: fully dynamic -- the path comes from a response field and
	// cannot be reconstructed at all.
	_ = c.Stream(ctx, at.ContentPath, nil, "dest", 0)
}
