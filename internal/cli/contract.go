// The command line's half of contract selection: the ci rows.
//
// The registry itself is pkg/client's. What stays here is what pkg/ cannot
// name: the ci adapters are internal, so the jenkins-2 and
// github-actions-saas-v3 rows in pkgclient.Contracts() carry only their
// identity, and their constructors live in ciAdapters below, keyed by the
// same contract id.
//
// pkg/client is imported as pkgclient throughout internal/cli. This package
// already uses `client` for the (*Env).client method and for many locals, and
// a local named client would silently shadow the package for the rest of its
// scope.
package cli

import (
	"github.com/bppdddqqqq/antler/internal/ci"
	ghci "github.com/bppdddqqqq/antler/internal/ci/githubv3"
	"github.com/bppdddqqqq/antler/internal/ci/jenkinsv2"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// adapterDeps is pkgclient.Deps plus what only a ci adapter reads.
type adapterDeps struct {
	pkgclient.Deps
	// JenkinsRepos is jenkins.repos, keyed by repository slug: what joins a
	// repository to its builds, handed to the CI adapter so that the join
	// (ci.RepoBuilds) is the adapter's and the CLI never reads it. It comes
	// from the effective configuration -- profile and central project config
	// -- which a repository's own .antler/project.json or committed marker
	// cannot reach: both refuse a jenkins section (config.ParseProjectConfig,
	// config.ParseMarker).
	JenkinsRepos map[string]config.JenkinsRepo
}

// The ci constructor shapes. A nil one is the spelling of an empty cell, as
// for pkgclient's: a role a contract cannot fill answers false BY NAME.
type (
	ciCtor func(adapterDeps) ci.CI
	// ciWriterCtor rebuilds, runs and aborts, and nothing else: see ci.Writer. Its
	// reader stays GET only: the writer is a separate type, built with the
	// gate as its Sender.
	ciWriterCtor func(adapterDeps, ci.Sender) ci.Writer
)

// ciAdapters is the ci column of the registry, keyed by contract id. Every key
// must be a row of pkgclient.Contracts() -- that row is what a source resolves
// to and what the supported list names -- and that row must have no
// constructor of its own (TestEveryCIAdapterNamesAContractThePublicRegistryCarries).
var ciAdapters = map[string]struct {
	CI       ciCtor
	CIWriter ciWriterCtor
}{
	"jenkins-2": {
		CI: func(d adapterDeps) ci.CI { return jenkinsv2.NewJoined(d.Client, jenkinsRepos(d.JenkinsRepos)) },
		CIWriter: func(d adapterDeps, s ci.Sender) ci.Writer {
			return jenkinsv2.NewWriter(d.Client, d.Host(), s)
		},
	},
	// GitHub Actions reads github.repos, handed over as Deps.Projects (the
	// source's kind is its settings section), so the adapter reads no
	// configuration package. Its writer takes the gate's Sender as Jenkins'
	// does: every re-run, dispatch and cancel goes through write.CallReply.
	"github-actions-saas-v3": {
		CI: func(d adapterDeps) ci.CI { return ghci.New(d.Client, d.Projects) },
		CIWriter: func(d adapterDeps, s ci.Sender) ci.Writer {
			return ghci.NewWriter(d.Client, d.Projects, s)
		},
	},
}

// jenkinsRepos is the configuration's jenkins.repos in the adapter's own
// type, so internal/ci/jenkinsv2 reads no configuration package.
func jenkinsRepos(m map[string]config.JenkinsRepo) map[string]jenkinsv2.Repo {
	out := make(map[string]jenkinsv2.Repo, len(m))
	for slug, r := range m {
		out[slug] = jenkinsv2.Repo{Branches: r.Branches, PullRequests: r.PullRequests}
	}
	return out
}

// contractServesRole is pkgclient.ServesRole with the ci role answered here,
// where the ci constructors are.
func contractServesRole(id string, role config.Role) bool {
	if role == config.RoleCI {
		if _, ok := pkgclient.ContractByID(id); !ok {
			return false
		}
		return ciAdapters[id].CI != nil
	}
	return pkgclient.ServesRole(id, role)
}

// contractWritesRole is pkgclient.WritesRole with the ci role answered here.
func contractWritesRole(id string, role config.Role) bool {
	if role == config.RoleCI {
		if _, ok := pkgclient.ContractByID(id); !ok {
			return false
		}
		return ciAdapters[id].CIWriter != nil
	}
	return pkgclient.WritesRole(id, role)
}
