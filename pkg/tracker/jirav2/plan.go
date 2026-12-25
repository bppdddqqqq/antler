package jirav2

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/jsonorder"
	"github.com/bppdddqqqq/antler/pkg/tracker"
)

var _ tracker.BoardPlanWriter = (*Adapter)(nil)

func (a *Adapter) OpenSprints(ctx context.Context, board int64) ([]tracker.Sprint, error) {
	return a.sprints(ctx, board, "active,future")
}

func (a *Adapter) Backlog(ctx context.Context, q tracker.BoardIssueQuery, limit int) ([]tracker.BoardCard, int, error) {
	return a.boardCards(ctx, q, true, limit)
}

// Rank answers 204, or 207 with a verdict per issue when some were refused, so
// a success status alone is not one.
func (a *Adapter) Rank(ctx context.Context, keys []string, before, after string) error {
	if (before == "") == (after == "") || len(keys) == 0 {
		return fmt.Errorf("ranking takes the issues to move, and one issue to put them before or after")
	}
	body := jsonorder.New().Set("issues", keys)
	if before != "" {
		body.Set("rankBeforeIssue", before)
	} else {
		body.Set("rankAfterIssue", after)
	}
	raw, err := a.send(ctx, "PUT", "/rest/agile/1.0/issue/rank", nil, body)
	if err != nil {
		return err
	}
	var some struct {
		Entries []struct {
			Key    string   `json:"issueKey"`
			Status int      `json:"status"`
			Errors []string `json:"errors"`
		} `json:"entries"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &some) != nil {
		return nil
	}
	for _, e := range some.Entries {
		if e.Status >= 400 || len(e.Errors) > 0 {
			return fmt.Errorf("Jira did not move %s: %s", e.Key, strings.Join(e.Errors, "; "))
		}
	}
	return nil
}

func (a *Adapter) MoveToSprint(ctx context.Context, sprint int64, keys []string) error {
	_, err := a.send(ctx, "POST", "/rest/agile/1.0/sprint/"+strconv.FormatInt(sprint, 10)+"/issue", nil,
		jsonorder.New().Set("issues", keys))
	return err
}

func (a *Adapter) MoveToBacklog(ctx context.Context, keys []string) error {
	_, err := a.send(ctx, "POST", "/rest/agile/1.0/backlog/issue", nil, jsonorder.New().Set("issues", keys))
	return err
}
