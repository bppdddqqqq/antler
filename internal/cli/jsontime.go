package cli

import "time"

// isoMillis is the one spelling of a point in time in a --json document: the
// ISO 8601 / RFC 3339 form every other document already carries -- a pull
// request's updated, a build's started, a board's latest -- as UTC.
//
// Epoch milliseconds are how the seen-marks and the quiet clock COMPUTE
// (state.Epoch, prQuietSince), and they stay that way internally; this is only
// how one is written out. `log --json` and `status --json` wrote them as bare
// numbers, so a program reading antler's output had two time formats to parse
// depending on the command.
//
// The fraction is always three digits, as Jira's own stamps carry it:
// RFC3339Nano drops trailing zeros, so 110 ms would print as ".11" and a
// sorted column of them would not line up.
//
// A zero is "no timestamp" -- the model's own way of saying it -- and comes
// back nil, which marshals as null, rather than as 1970-01-01.
func isoMillis(ms int64) any {
	if ms == 0 {
		return nil
	}
	return time.UnixMilli(ms).UTC().Format(isoMillisLayout)
}

const isoMillisLayout = "2006-01-02T15:04:05.000Z07:00"

// parseISOMillis is isoMillis read back: a decoder of antler's own --json,
// which the suite's tests are. An empty or unparseable string is 0.
func parseISOMillis(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}
