// Package transfer is the file `antler context --export` writes: what a
// project resolves to -- its organisations' configuration, repositories and
// credentials -- for another device to open. It is NOT encrypted. Whoever holds the file holds the tokens, and
// moving it safely is the job of the person who asked for it.
package transfer

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Version is the one this build writes, and the newest it reads.
const Version = 1

// ErrNotTransfer is a document that is not a transfer file: a plain profile,
// say, which a reader may still want to open as one.
var ErrNotTransfer = errors.New("not an antler transfer file")

// File is the whole document.
type File struct {
	Version int `json:"antlerTransfer"`
	// Project is the project it was written for, "" for a bare organisation.
	Project string `json:"project,omitempty"`
	// Organisations are the ones the project binds, primary first.
	Organisations []Organisation `json:"organisations"`
	// Profiles are the profile documents those need, as written: their own,
	// those of the organisations they extend, and those declaring their
	// sources, in search-path order.
	Profiles    []json.RawMessage `json:"profiles"`
	Credentials []Credential      `json:"credentials"`
}

// Organisation is one the project binds. Repositories are the ones its code
// host is configured to list, in the form that host's adapter takes:
// PROJECT/slug or owner/name.
type Organisation struct {
	Name         string   `json:"name"`
	Repositories []string `json:"repositories"`
	// Projects are what its issue tracker lists for this project: a Jira
	// project's keys, or the repositories holding the issues elsewhere.
	Projects []string `json:"projects,omitempty"`
}

// Credential is one stored secret under the key the profile names it by. Host
// is the origin it is bound to, and the reader must keep it: transport.New
// refuses a credential bound anywhere but the host it sends to.
type Credential struct {
	Key     string `json:"key"`
	Host    string `json:"host"`
	Account string `json:"account,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Token   string `json:"token"`
}

// Stored is c as a SecretStore hands it over.
func (c Credential) Stored() transport.Credential {
	return transport.Credential{Token: c.Token, Account: c.Account, Kind: c.Kind, Host: c.Host}
}

// Parse reads a transfer file. Its errors never quote the document, which
// holds tokens.
func Parse(raw []byte) (*File, error) {
	var probe struct {
		Version *int `json:"antlerTransfer"`
	}
	if json.Unmarshal(raw, &probe) != nil || probe.Version == nil {
		return nil, ErrNotTransfer
	}
	if *probe.Version != Version {
		return nil, fmt.Errorf("this file is transfer version %d, and this antler reads version %d; update it", *probe.Version, Version)
	}
	var f File
	if json.Unmarshal(raw, &f) != nil {
		return nil, errors.New("the transfer file is damaged")
	}
	cat, err := f.Catalog()
	if err != nil {
		return nil, err
	}
	if len(f.Organisations) == 0 {
		return nil, errors.New("the transfer file names no organisation")
	}
	var sources []config.Source
	for _, o := range f.Organisations {
		org, ok := cat.Organisations[o.Name]
		if !ok {
			return nil, fmt.Errorf("the transfer file has no profile for the organisation %q", o.Name)
		}
		roles, _ := cat.RolesOf(org)
		for _, s := range roles {
			sources = append(sources, s)
		}
	}
	// A token is only taken for a server the profile sends that key to, so a
	// file cannot leave behind one for some other host.
	for _, c := range f.Credentials {
		wanted := false
		for _, s := range sources {
			wanted = wanted || s.CredentialKey == c.Key && transport.Origin(s.Host) == c.Host
		}
		if !wanted || c.Token == "" {
			return nil, fmt.Errorf("the transfer file's credential %q does not match a server in it", c.Key)
		}
	}
	return &f, nil
}

// Catalog is the configuration the file's profiles make together.
func (f *File) Catalog() (*config.Catalog, error) {
	var docs []*config.Document
	for i, raw := range f.Profiles {
		d, err := config.ParseProfile(raw, fmt.Sprintf("profile %d of the transfer file", i+1))
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return config.BuildCatalog(docs), nil
}
