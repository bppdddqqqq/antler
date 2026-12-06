//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// B2 end to end. Stream's refusal to follow a planted .part means something
// only in a folder nobody else can write, so a download must not start in
// one others can: it is refused by name before anything is fetched into it.
func TestAttachmentGetRefusesAFolderOthersCanWrite(t *testing.T) {
	env, _ := versionedPageEnv(t, "spec.yaml")
	dir := pageAttachmentDir("77")
	root := filepath.Dir(dir)
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	err := runRegistered(t, env, pageAttachmentGetRegistration(), "77")
	if err == nil || !strings.Contains(err.Error(), root+" is writable by others") {
		t.Fatalf("err = %v, want %s refused as writable by others", err, root)
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Fatal("the page's folder was made inside it anyway")
	}
}
