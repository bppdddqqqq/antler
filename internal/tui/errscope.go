package tui

import "github.com/bppdddqqqq/antler/pkg/transport"

// errScope is what a banner is about: the list it was raised on, and -- for a
// detail read -- the row. hostWide is a failure every read will share, which
// therefore belongs to no row (see transport.HostWide).
type errScope struct {
	key      cacheKey
	list     string
	row      int
	listWide bool
	hostWide bool
}

// raiseErr puts a failed read on the banner, if the read is about what is on
// show: the current list's own key, or a read sent for the row the cursor is
// on. Anything else -- a read for a row the cursor has left, or a screen that
// has been closed -- is cached and drawn where it belongs when that is shown
// again, and says nothing here. It answers whether the banner went up, so the
// caller sets "read failed" only when it did.
func (m *model) raiseErr(k cacheKey, err error) bool {
	scope := errScope{key: k, list: m.listKey.joined, row: m.list.Selected,
		listWide: k.joined == m.listKey.joined, hostWide: transport.HostWide(err)}
	forThisRow := m.selectFor.list == m.listKey.joined && m.selectFor.row == m.list.Selected &&
		m.selectKeys[k.joined]
	if !scope.hostWide && !scope.listWide && !forThisRow {
		return false
	}
	m.err, m.errOn = err, scope
	m.noteErr(err)
	return true
}

// clearStaleErr drops a banner that is no longer about anything on show: its
// list is not the one on screen, or -- for a row's read -- the cursor is on
// another row. It runs on every selection, which is every move and every
// reload, so the banner follows the cursor rather than outliving it.
func (m *model) clearStaleErr() {
	if m.err == nil || m.errOn.hostWide {
		return
	}
	if m.errOn.list != m.listKey.joined || (!m.errOn.listWide && m.errOn.row != m.list.Selected) {
		m.err = nil
	}
}

// clearErrFor drops the banner when key's read has now succeeded, or when any
// read has and the banner was host-wide: the host answered, so it is back.
func (m *model) clearErrFor(k cacheKey) {
	if m.err != nil && (m.errOn.hostWide || m.errOn.key.joined == k.joined) {
		m.err = nil
	}
}
