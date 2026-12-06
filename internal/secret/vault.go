package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bppdddqqqq/antler/internal/envvar"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The vault is one encrypted file holding every credential, under one key the
// operating system holds.
//
// Why a file at all, when the OS store was already keeping secrets: a
// credential is a Token, an Account and a Kind, and the OS stores model a
// string. Four per-source items could hold four tokens and had nowhere to put
// the other two fields -- which is the objection the design's D5 records, and
// why `antler` owns the model and the OS store holds one key.
//
// What protects it: AES-256-GCM, a fresh nonce per write, over a file mode
// 0600, under a 32-byte key that never touches the disk. The plaintext is never
// written anywhere, including to a temporary file: the .tmp sibling this writes
// through holds ciphertext, exactly as the final file does.
//
// The magic predates the rename and stays: it identifies a file format, every
// vault already on disk begins with it, and a new spelling would need a second
// format version to say nothing new.
const (
	vaultMagic   = "atlvlt"
	vaultVersion = 1
	nonceLen     = 12
	keyLen       = 32
)

// VaultPath is where the vault lives: beside the user's config, because it is
// per-user state that is not re-fetchable and so has no business in the cache.
func VaultPath() string {
	if p := envvar.Get("VAULT"); p != "" {
		return p
	}
	// Beside config.json, wherever $ANTLER_CONFIG / $XDG_CONFIG_HOME put it,
	// so the vault follows the config rather than needing its own rule.
	return filepath.Join(filepath.Dir(config.Path()), "credentials.enc")
}

type vault struct {
	kr   keyring
	path string

	// trust is where an unbound credential's hosts come from (bind.go):
	// config.TrustedCredentialHosts for the store every command opens, nil
	// -- nothing vouches for anything -- for a test's vault until it says
	// otherwise. Read once per vault, on the first unbound credential.
	trust     trustedFunc
	trustOnce sync.Once
	trustMap  map[string][]string
	trustErr  error

	// mu serialises this process's writes, and lock (below) every process's.
	// Binding writes on a read path, and the TUI builds clients from several
	// goroutines at once; two read-modify-write cycles interleaved would drop
	// one's change -- and a bind in a long-running TUI dropping the
	// credential `antler auth add` stored a moment before in another terminal
	// is a credential lost, not a bind.
	mu sync.Mutex
}

// writeWait is how long a write waits for another process's write to finish.
// A write is milliseconds; this is generous so a slow disk never fails
// `antler auth add`, and bounded so a wedged process cannot hang it.
const writeWait = 5 * time.Second

// lock is the vault's write lock: this process's mutex, then the advisory
// file lock beside the vault that every antler takes before a
// read-modify-write. The directory is made first, as save makes it.
func (v *vault) lock(wait time.Duration) (unlock func(), err error) {
	v.mu.Lock()
	if err := os.MkdirAll(filepath.Dir(v.path), 0o700); err != nil {
		v.mu.Unlock()
		return nil, err
	}
	release, err := lockPath(v.path+".lock", wait)
	if err != nil {
		v.mu.Unlock()
		return nil, fmt.Errorf("could not take the write lock beside %s within %s -- another antler may be writing it: %w",
			v.path, wait, err)
	}
	return func() { release(); v.mu.Unlock() }, nil
}

// Open is the credential store every command reads through.
func Open() Store {
	return &vault{kr: openKeyring(), path: VaultPath(), trust: config.TrustedCredentialHosts}
}

// newVault is the seam a test uses: a fake keyring and a temp path, so nothing
// in the suite needs a real credential store or a real terminal.
func newVault(kr keyring, path string) *vault { return &vault{kr: kr, path: path} }

// Exists says whether a vault file is present, which is what `doctor.sh` and
// `antler auth list` report. It reads nothing and decrypts nothing.
func (v *vault) Exists() bool {
	_, err := os.Stat(v.path)
	return err == nil
}

// Get resolves in one order and stops at the first hit: the vault, then the
// legacy per-service item an older build wrote.
//
// A legacy hit is returned and NOT copied into the vault. Silently relocating
// somebody's secrets is the thing the design forbids, and "it was only a copy"
// does not change that a write happened nobody asked for. The copy is `antler auth
// migrate`, which the user runs. The fallback is silent on both streams: a
// hint here would land in the middle of every --json document, and rail 8 says
// bookkeeping never dirties a read.
func (v *vault) Get(service string) (transport.Credential, error) {
	creds, err := v.load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return transport.Credential{}, err
	}
	if c, ok := creds[service]; ok {
		return c, nil
	}
	tok, legacyErr := v.kr.get(service)
	if legacyErr != nil {
		// Not the keyring's own message. That one names the OS credential
		// store -- `security add-generic-password`, `secret-tool store`,
		// `cmdkey /add` -- which is correct where it is raised for the MASTER
		// key, and wrong here: a source's credential lives in the vault now,
		// so following it writes the token where only the legacy fallback
		// looks and the next read fails the same way.
		//
		// Both stores are named rather than just the vault, because a keyring
		// cannot tell "no such item" from "could not be reached": every
		// platform's get() collapses them. Claiming the credential is absent
		// would be a guess when the store is merely locked.
		return transport.Credential{}, fmt.Errorf("no credential for %q: not in the vault, and the OS credential store did not answer with one either.\n"+
			"  store one with:  antler auth add %s\n"+
			"  or fill every gap at once:  antler auth setup", service, service)
	}
	// No Kind: a credential stored before the vault existed says nothing
	// about its scheme, so the source's kind decides, exactly as it did.
	return transport.Credential{Token: tok}, nil
}

// InVault says whether this service is in the vault as opposed to only in the
// legacy store. `antler auth list` and `doctor.sh` report a pending migration from
// it; nothing about a read path depends on it.
func (v *vault) InVault(service string) bool {
	creds, err := v.load()
	if err != nil {
		return false
	}
	_, ok := creds[service]
	return ok
}

func (v *vault) Put(service string, c transport.Credential) error {
	if c.Token == "" {
		return fmt.Errorf("refusing to store an empty credential for %q", service)
	}
	unlock, err := v.lock(writeWait)
	if err != nil {
		return err
	}
	defer unlock()
	creds, err := v.load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if creds == nil {
		creds = map[string]transport.Credential{}
	}
	creds[service] = c
	return v.save(creds)
}

func (v *vault) Delete(service string) error {
	unlock, err := v.lock(writeWait)
	if err != nil {
		return err
	}
	defer unlock()
	creds, err := v.load()
	if err != nil {
		return err
	}
	if _, ok := creds[service]; !ok {
		return fmt.Errorf("the vault holds no credential for %q", service)
	}
	delete(creds, service)
	return v.save(creds)
}

func (v *vault) List() ([]string, error) {
	creds, err := v.load()
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return sortedKeys(creds), nil
}

// ---------------------------------------------------------------- the key ---

// key reads the master key, creating one on first use.
//
// create is false on every read path: a missing key there means the vault file
// is unreadable and the user needs to hear that, not have a fresh key minted
// under a file the old key encrypted.
func (v *vault) key(create bool) ([]byte, error) {
	service := vaultKeyService
	enc, err := v.kr.get(service)
	if err == nil {
		raw, decErr := base64.StdEncoding.DecodeString(enc)
		if decErr != nil {
			return nil, fmt.Errorf("the vault key in the OS credential store is not valid base64; "+
				"it may have been edited by hand (%s)", service)
		}
		if len(raw) != keyLen {
			return nil, fmt.Errorf("the vault key is %d bytes, want %d (%s)", len(raw), keyLen, service)
		}
		return raw, nil
	}
	if !create {
		// The second line is for whoever did set the vault up, under the
		// name antler had before it was antler: that key is never read, and
		// auth migrate would refuse too. The old name is not read even to
		// say so, so the line is said to everyone; CHANGELOG has the copy.
		return nil, fmt.Errorf("no vault key in the OS credential store (%s).\n"+
			"  If you have not set up the vault yet:  antler auth migrate\n"+
			"  If you have: a key stored by a build from before antler was named is not read; see CHANGELOG", vaultKeyService)
	}
	raw := make([]byte, keyLen)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("could not generate a vault key: %w", err)
	}
	if err := v.kr.put(vaultKeyService, base64.StdEncoding.EncodeToString(raw)); err != nil {
		return nil, err
	}
	return raw, nil
}

// --------------------------------------------------------------- the file ---

func (v *vault) load() (map[string]transport.Credential, error) {
	blob, err := os.ReadFile(v.path)
	if err != nil {
		return nil, err
	}
	if len(blob) < len(vaultMagic)+1+nonceLen {
		return nil, fmt.Errorf("%s is too short to be a vault file", v.path)
	}
	if string(blob[:len(vaultMagic)]) != vaultMagic {
		return nil, fmt.Errorf("%s is not a vault file", v.path)
	}
	if ver := blob[len(vaultMagic)]; ver != vaultVersion {
		return nil, fmt.Errorf("%s is vault format %d; this antler understands %d. Upgrade antler rather than editing the file",
			v.path, ver, vaultVersion)
	}
	k, err := v.key(false)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(k)
	if err != nil {
		return nil, err
	}
	off := len(vaultMagic) + 1
	nonce, ct := blob[off:off+nonceLen], blob[off+nonceLen:]
	plain, err := gcm.Open(nil, nonce, ct, []byte(vaultMagic))
	if err != nil {
		return nil, fmt.Errorf("%s could not be decrypted with the key in the OS credential store. "+
			"The file and the key have to be replaced together", v.path)
	}
	creds := map[string]transport.Credential{}
	if err := json.Unmarshal(plain, &creds); err != nil {
		return nil, fmt.Errorf("%s decrypted but does not hold credentials: %w", v.path, err)
	}
	return creds, nil
}

func (v *vault) save(creds map[string]transport.Credential) error {
	k, err := v.key(true)
	if err != nil {
		return err
	}
	gcm, err := newGCM(k)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(creds)
	if err != nil {
		return err
	}
	// A fresh nonce every time, never derived from anything. GCM's failure
	// under nonce reuse is catastrophic rather than graceful, which is why the
	// whole file is re-encrypted on every write rather than appended to.
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("could not generate a nonce: %w", err)
	}
	out := make([]byte, 0, len(vaultMagic)+1+nonceLen+len(plain)+gcm.Overhead())
	out = append(out, vaultMagic...)
	out = append(out, vaultVersion)
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, plain, []byte(vaultMagic))

	if err := os.MkdirAll(filepath.Dir(v.path), 0o700); err != nil {
		return err
	}
	// Through a .tmp sibling and renamed, so an interrupted write leaves the
	// previous vault intact rather than a truncated one. What lands in the
	// temporary file is ciphertext: no plaintext is written to disk at any
	// point, which is the rail this phase had to keep while introducing a file.
	//
	// The sibling's name is unique per write: a bind (bind.go) writes on a
	// read path, so two processes can save at once, and one fixed name let
	// the second truncate the first's file between its write and its rename
	// -- a vault cut short is every credential lost at once.
	f, err := os.CreateTemp(filepath.Dir(v.path), filepath.Base(v.path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if _, err := f.Write(out); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, v.path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// isNotExist says "there is no vault file yet", which is a normal state rather
// than a failure: a fresh machine has none, and every caller that can proceed
// without one asks through here rather than matching on os.ErrNotExist itself.
func isNotExist(err error) bool { return errors.Is(err, os.ErrNotExist) }

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// OpenInMemory returns a vault whose OS-store half is an in-memory map, so a
// test can exercise the vault, the legacy fallback and migration without a real
// credential store and without a terminal.
//
// It is a TEST SEAM and has no production caller:
// TestNoProductionCodeOpensAnInMemoryVault fails the build if one appears. The
// alternative was exporting the keyring interface, which would let any caller
// supply a credential store of its own -- and "where did this credential come
// from" is a question this package exists to keep answerable.
func OpenInMemory(path string) Store {
	return &vault{kr: &memoryKeyring{items: map[string]string{}}, path: path}
}

// Seed puts a per-service item in the in-memory OS store, standing in for what
// an older build left behind. Only an in-memory vault has one.
func Seed(s Store, service, value string) bool {
	v, ok := s.(*vault)
	if !ok {
		return false
	}
	m, ok := v.kr.(*memoryKeyring)
	if !ok {
		return false
	}
	m.items[service] = value
	return true
}

// Trust sets where an in-memory vault's unbound credentials find the hosts
// they may go to -- config.TrustedCredentialHosts itself, under
// config.SetTrustedHomeForTest, or a function standing in for it. Without it
// a test's vault vouches for nothing. Only an in-memory vault takes one.
func Trust(s Store, hosts func() (map[string][]string, error)) bool {
	v, ok := s.(*vault)
	if !ok {
		return false
	}
	if _, ok := v.kr.(*memoryKeyring); !ok {
		return false
	}
	v.trust = hosts
	return true
}

type memoryKeyring struct{ items map[string]string }

func (m *memoryKeyring) get(service string) (string, error) {
	v, ok := m.items[service]
	if !ok {
		return "", fmt.Errorf("no item for service %q", service)
	}
	return v, nil
}
func (m *memoryKeyring) put(service, value string) error { m.items[service] = value; return nil }
func (m *memoryKeyring) remove(service string) error     { delete(m.items, service); return nil }
