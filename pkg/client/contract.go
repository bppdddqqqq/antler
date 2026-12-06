// Contract selection: one table replacing three spellings of one question.
//
// Selection used to be kindServesRole plus a `switch s.Kind` inside each of
// the command line's newCode/newIssues/newWiki, which are now Opener's Code,
// Issues and Wiki. Adding a version axis to three places is how two
// of them diverge, which kindServesRole's own doc comment warned about.
//
// The contract id is <product>-<deployment>-<baseline>, because the REST path
// version does not identify a contract: Bitbucket DC 10.4's published
// specification carries 368 paths and not one "1.0" -- every versioned segment
// is the literal string "latest", which by construction distinguishes nothing.
// The field that does carry it is info.version, and it names the product
// release. See D2.
//
// The registry lives in pkg/ so that anything holding a configuration can ask
// which adapter serves a source without the command line. The CI rows'
// constructors are the one part that stays behind in internal/cli: the ci
// adapters are not public, so jenkins-2 is an identity row here (ID, kind,
// deployment) and internal/cli's ciAdapters supplies its constructors.
package client

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	bbforge "github.com/bppdddqqqq/antler/pkg/forge/bitbucketv1"
	ghforge "github.com/bppdddqqqq/antler/pkg/forge/githubv3"
	glforge "github.com/bppdddqqqq/antler/pkg/forge/gitlabv4"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	ghtracker "github.com/bppdddqqqq/antler/pkg/tracker/githubv3"
	gltracker "github.com/bppdddqqqq/antler/pkg/tracker/gitlabv4"
	"github.com/bppdddqqqq/antler/pkg/tracker/jirav2"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
	"github.com/bppdddqqqq/antler/pkg/wiki/confluencev1"
	glwiki "github.com/bppdddqqqq/antler/pkg/wiki/gitlabv4"
)

// Deps is everything any adapter constructor may need.
//
// A struct rather than a parameter list, because the list already differs by
// adapter: GitLab's tracker and wiki take the source name and the projects
// they address, while Jira's and Confluence's take neither. Passing the union
// as positional arguments would mean every constructor carrying parameters it
// ignores, and a sixth field later would touch every signature here.
//
// The command line's own deps embed this and add jenkins.repos, which only
// its CI adapter reads.
type Deps struct {
	Client *transport.Client
	Source config.Source
	// Contract is what the source resolved to. A constructor reads its
	// Deployment and BasePath from here rather than re-deriving either from
	// the host, which is what keeps the Cloud rule in one place.
	Contract Contract
	// Projects is what this role addresses on this source. For GitLab it is
	// the same `repos` list all three roles use, because a GitLab project is
	// the container for all three -- which is the consequence of gitlab being
	// the first kind to fill every role.
	Projects []string
}

// Host and Name spare each constructor from reaching into Source itself.
func (d Deps) Host() string { return d.Source.Host }
func (d Deps) Name() string { return d.Source.Name }

// The constructor shapes, one per role plus the two writers. A nil one is the
// spelling of an empty cell and carries the weight the old empty cell did: a
// role a contract cannot fill must answer false BY NAME, never panic.
type (
	IssuesCtor func(Deps) tracker.Issues
	CodeCtor   func(Deps) forge.Code
	WikiCtor   func(Deps) wiki.Wiki
	// The writer constructors are separate from the readers because reading
	// and writing are separately implemented: a contract may be readable and
	// not yet writable, and the refusal for that case says so in its own
	// words rather than claiming no adapter exists.
	CodeWriterCtor   func(Deps, forge.Sender) forge.Code
	IssuesWriterCtor func(Deps, tracker.Sender) tracker.IssueWriter
)

// Contract is one row of the registry: which adapter serves a source of one
// kind and deployment, in each role.
type Contract struct {
	ID   string // "jira-dc-11"
	Kind string // must match Source.Kind: it is the settings section name
	// Deployment is "dc" | "cloud" | "saas". The two deployments are
	// asymmetric in kind, not merely in number: a DC deployment sits at a
	// product release that can be named and pinned, while Cloud is
	// continuously deployed and its own document version is a build hash, so
	// "Cloud" is itself the version.
	Deployment string
	// BasePath is the path prefix this contract's adapter builds on.
	// Confluence is why it exists: v1 is /rest/api on Data Center and
	// /wiki/rest/api on Cloud -- same version, two base paths, and no way to
	// tell them apart except by being told which deployment this is. Empty
	// means the adapter's own default.
	BasePath string
	// Spec is the vendored pruned specification under tests/fixtures/specs/,
	// or "" for a contract nothing is vendored for. GitLab's is "" on purpose:
	// its published document declares zero /discussions paths while the
	// adapter calls them four times, so a report generated from it would be
	// noise rather than signal. See D10.
	Spec string

	Issues IssuesCtor
	Code   CodeCtor
	Wiki   WikiCtor
	// CodeWriter is the writing half of the code role. A contract with Code
	// set and CodeWriter nil is readable but not writable, which is a real
	// state and not an oversight.
	CodeWriter CodeWriterCtor
	// IssuesWriter is the same for the issues role.
	IssuesWriter IssuesWriterCtor
}

// Contracts is the registry. An ordered slice rather than a map, for the
// reason the command registry is one: Go randomises map iteration, and a
// registry's order is what a caller ranging over it sees. (unknownContractErr
// sorts the ids itself, so the supported-set listing does not depend on it.)
//
// Every row the command line can resolve to is here, the ci ones included,
// even though their constructors are not: the supported list a pinned typo
// is shown must name every contract this build knows.
func Contracts() []Contract {
	return []Contract{
		{ID: "jira-dc-11", Kind: "jira", Deployment: "dc", Spec: "jira-dc-11.json",
			Issues: func(d Deps) tracker.Issues { return jirav2.New(d.Client, d.Contract.Deployment) },
			IssuesWriter: func(d Deps, s tracker.Sender) tracker.IssueWriter {
				return jirav2.NewWriter(d.Client, d.Contract.Deployment, s)
			}},
		// Cloud serves /rest/api/2 (HTTP 200, measured on two tenants) and
		// returns a v2 description as a plain string, so it reuses jirav2
		// wholesale and ADF is a fidelity question rather than a reach one.
		// The published specification documents zero v2 paths; the server
		// disagreed, and the server wins.
		{ID: "jira-cloud", Kind: "jira", Deployment: "cloud", Spec: "jira-cloud.json",
			Issues: func(d Deps) tracker.Issues { return jirav2.New(d.Client, d.Contract.Deployment) },
			IssuesWriter: func(d Deps, s tracker.Sender) tracker.IssueWriter {
				return jirav2.NewWriter(d.Client, d.Contract.Deployment, s)
			}},
		{ID: "bitbucket-dc-10", Kind: "bitbucket", Deployment: "dc", Spec: "bitbucket-dc-10.json",
			Code: func(d Deps) forge.Code { return bbforge.New(d.Client, d.Host(), d.Name()) },
			CodeWriter: func(d Deps, s forge.Sender) forge.Code {
				return bbforge.NewWriter(d.Client, d.Host(), d.Name(), s)
			}},
		// Bitbucket Cloud is a different API with the same name, not a newer
		// Bitbucket DC: /2.0 at api.bitbucket.org. No adapter implements it,
		// so it refuses by name.
		{ID: "bitbucket-cloud", Kind: "bitbucket", Deployment: "cloud", Spec: "bitbucket-cloud.json"},
		{ID: "confluence-dc-10", Kind: "confluence", Deployment: "dc", Spec: "confluence-dc-10.json",
			Wiki: func(d Deps) wiki.Wiki { return confluencev1.New(d.Client, d.Contract.BasePath) }},
		// Cloud serves body.storage, so this is a base-path change rather
		// than a second ADF consumer -- but no source resolves here yet, so
		// the constructor stays nil until phase 7 wires it.
		{ID: "confluence-cloud", Kind: "confluence", Deployment: "cloud", BasePath: "/wiki/rest/api", Spec: "confluence-cloud.json",
			// Measured (P0, 2026-09-21): on a *.atlassian.net site
			// /rest/api/space answers 404 while /wiki/rest/api/space answers
			// 401 -- the prefix is required, not merely accepted.
			Wiki: func(d Deps) wiki.Wiki { return confluencev1.New(d.Client, d.Contract.BasePath) }},
		// gitlab is the first contract to fill all three roles, as of phase
		// 6. The consequence is worth stating rather than discovering: the
		// projects its issues and wiki roles address are the SAME repos list
		// the code role uses, because a GitLab project is the container for
		// all three -- which is why Deps carries Projects at all.
		{ID: "gitlab-saas-v4", Kind: "gitlab", Deployment: "saas", Spec: "",
			Code: func(d Deps) forge.Code { return glforge.New(d.Client, d.Host(), d.Name()) },
			CodeWriter: func(d Deps, s forge.Sender) forge.Code {
				return glforge.NewWriter(d.Client, d.Host(), d.Name(), s)
			},
			Issues: func(d Deps) tracker.Issues { return gltracker.New(d.Client, d.Name(), d.Projects) },
			IssuesWriter: func(d Deps, s tracker.Sender) tracker.IssueWriter {
				return gltracker.NewWriter(d.Client, d.Name(), d.Projects, s)
			},
			Wiki: func(d Deps) wiki.Wiki { return glwiki.New(d.Client, d.Name(), d.Projects) }},
		// github fills code and issues, and deliberately NOT wiki: a GitHub
		// wiki is a git repository rather than an API, so there is nothing for
		// a wiki adapter to read and claiming the role would be the false
		// equivalence Capabilities exists to prevent.
		//
		// Deployment is saas. GitHub Enterprise Server is a different
		// deployment with a different base path (/api/v3) and earns its own
		// contract when somebody has one to measure against; declaring it now
		// would be D11's version-pinning mistake in a different costume.
		{ID: "github-saas-v3", Kind: "github", Deployment: "saas", Spec: "github-saas-v3.json",
			Code: func(d Deps) forge.Code { return ghforge.New(d.Client, d.Host(), d.Name()) },
			CodeWriter: func(d Deps, s forge.Sender) forge.Code {
				return ghforge.NewWriter(d.Client, d.Host(), d.Name(), s)
			},
			Issues: func(d Deps) tracker.Issues { return ghtracker.New(d.Client, d.Name(), d.Projects) },
			IssuesWriter: func(d Deps, s tracker.Sender) tracker.IssueWriter {
				return ghtracker.NewWriter(d.Client, d.Name(), d.Projects, s)
			}},
		// GitHub Actions fills only the ci role, and is an identity row for
		// the reason jenkins-2 is: the ci adapters are not public, so its
		// constructors are internal/cli's ciAdapters["github-actions-saas-v3"].
		//
		// It is a row of its own rather than a ci column on github-saas-v3,
		// though both speak the same REST v3 on the same host, because one row
		// does not serve roles from two places
		// (TestEveryCIAdapterNamesAContractThePublicRegistryCarries): the ci
		// role names a second github source on the same host with the same
		// credentialKey, pinned to this id. It is never a kind's default, so
		// adding it repoints no unpinned source. GitHub Enterprise Server is
		// excluded as for the code row above.
		{ID: "github-actions-saas-v3", Kind: "github", Deployment: "saas"},
		// jenkins fills only the ci role: it reads, and writes exactly three
		// things -- a rebuild, a run and an abort -- through a writer of its own. No
		// spec is vendored: Jenkins publishes none, so a conformance report
		// would have nothing to compare against.
		//
		// An identity row: the ci adapters are not public, so its
		// constructors are internal/cli's ciAdapters["jenkins-2"]. The row
		// stays so a jenkins source resolves and the supported list names it.
		{ID: "jenkins-2", Kind: "jenkins", Deployment: "dc"},
	}
}

// defaultContract is what an UNPINNED source of each kind resolves to.
// Declared as a table rather than "the first contract of that kind" so that
// adding a Cloud contract can never silently repoint a Data Center
// organisation.
var defaultContract = map[string]string{
	"jira":       "jira-dc-11",
	"bitbucket":  "bitbucket-dc-10",
	"confluence": "confluence-dc-10",
	"gitlab":     "gitlab-saas-v4",
	"github":     "github-saas-v3",
	"jenkins":    "jenkins-2",
}

// DefaultContractID picks the contract for a source that declares none: the
// Data Center one for its kind.
//
// **There is deliberately no host sniffing here.** An earlier revision made an
// unpinned source on a `*.atlassian.net` host default to the Cloud contract,
// so that a profile declaring nothing still reached Cloud. That is a guess,
// and the guess is what this whole design exists to remove: a Cloud site on a
// custom domain and a Data Center behind an `atlassian.net` vanity host each
// break it, silently and in opposite directions.
//
// Which deployment a source is, is a fact its operator knows for certain and
// nothing else can derive. So it is CONFIGURATION: a Cloud source declares
// `"contract": "jira-cloud"`, and a source that declares nothing is Data
// Center, which is what every unpinned source has always been. The adapters
// then read the deployment off the contract rather than each re-deriving it
// from a hostname -- which was three copies of one rule.
func DefaultContractID(s config.Source) (string, bool) {
	id, ok := defaultContract[s.Kind]
	return id, ok
}

// ErrNoContractForKind marks "this kind has no contract at all", as distinct
// from "this source pinned a contract id nobody has".
//
// The two must reach a caller differently. A constructor returns (nil, nil)
// for the first, so its caller produces the one refusal for that role -- which
// is what keeps the gate in one place and stops a credential being read for a
// source about to be refused. The second is a configuration mistake the user
// has to see, so it propagates.
var ErrNoContractForKind = errors.New("no contract for kind")

// AdapterContract is what the constructors ask. It folds "no contract for this
// kind" into the zero contract, whose constructors are all nil, so the
// "return nil, nil and let the caller refuse" path is preserved exactly. Any
// other error is a real one and comes back.
func AdapterContract(s config.Source) (Contract, error) {
	return adapterContract(Contracts(), s)
}

// adapterContract is AdapterContract against a given registry, which is what
// an Opener carrying its own Contracts resolves through.
func adapterContract(reg []Contract, s config.Source) (Contract, error) {
	c, _, err := contractFor(reg, s)
	if errors.Is(err, ErrNoContractForKind) {
		return Contract{}, nil
	}
	return c, err
}

// ContractByID is the registry row with this id.
func ContractByID(id string) (Contract, bool) {
	return contractByID(Contracts(), id)
}

func contractByID(reg []Contract, id string) (Contract, bool) {
	for _, c := range reg {
		if c.ID == id {
			return c, true
		}
	}
	return Contract{}, false
}

// ContractFor resolves a source to its contract.
//
// The bool is `pinned`: whether the source ASSERTED this contract or merely
// landed on it. doctor.sh reports the two differently, because "asserts
// nothing yet" and "asserts this and the server disagrees" send a reader to
// different places.
func ContractFor(s config.Source) (Contract, bool, error) {
	return contractFor(Contracts(), s)
}

// contractFor is ContractFor against a given registry. The default table is
// the same for every registry: a planted registry is for a test pinning a
// source to a contract the shipped one lacks, not for repointing a kind.
func contractFor(reg []Contract, s config.Source) (Contract, bool, error) {
	if s.Contract == "" {
		id, ok := DefaultContractID(s)
		if !ok {
			return Contract{}, false, fmt.Errorf("%w: %s", ErrNoContractForKind, UnimplementedKindErr(s))
		}
		c, ok := contractByID(reg, id)
		if !ok {
			// A default naming a contract the registry does not carry is a
			// programming error, not a configuration one, so it says so.
			return Contract{}, false, fmt.Errorf("internal: default contract %q for kind %q is not in the registry", id, s.Kind)
		}
		return c, false, nil
	}
	if c, ok := contractByID(reg, s.Contract); ok {
		return c, true, nil
	}
	return Contract{}, false, unknownContractErr(reg, s)
}

// ServesRole is the single predicate. It replaces kindServesRole, and the
// empty cells stay as load-bearing as the full ones.
//
// It answers issues, code and wiki. The ci role is answered by internal/cli,
// which alone holds the ci constructors; here it is false.
func ServesRole(id string, role config.Role) bool {
	c, ok := ContractByID(id)
	if !ok {
		return false
	}
	switch role {
	case config.RoleIssues:
		return c.Issues != nil
	case config.RoleCode:
		return c.Code != nil
	case config.RoleWiki:
		return c.Wiki != nil
	}
	return false
}

// WritesRole is the writer half of the same question. It is separate
// because readable-but-not-writable is a real state: bitbucket-cloud and
// confluence-cloud are in it, and so was every code host before P2a.
//
// It answers issues and code: no wiki writer exists. The ci role is answered
// by internal/cli, as for ServesRole.
func WritesRole(id string, role config.Role) bool {
	c, ok := ContractByID(id)
	if !ok {
		return false
	}
	switch role {
	case config.RoleIssues:
		return c.IssuesWriter != nil
	case config.RoleCode:
		return c.CodeWriter != nil
	}
	return false
}

// unknownContractErr names the id AND the supported set.
//
// "Unknown contract" alone leaves somebody pinned to jira-dc-9 with nowhere to
// go. The menu is what gradual version support rests on: a profile declaring a
// baseline this build has not got must be told which ones it has.
func unknownContractErr(reg []Contract, s config.Source) error {
	ids := make([]string, 0, len(reg))
	for _, c := range reg {
		ids = append(ids, c.ID)
	}
	sort.Strings(ids)
	return fmt.Errorf("source %q declares contract %q, which this build does not know.\n"+
		"  supported: %s", s.Name, s.Contract, strings.Join(ids, ", "))
}

// UnimplementedKindErr is the message for "nothing implements this source's
// kind at all" -- there is no adapter, forge or otherwise, and nothing in
// this codebase can talk to it. Do not use this for a kind whose contract
// accepts: a gitlab source has a real adapter, just not one the command
// line's pre-forge client() can reach yet, and that is a different, narrower
// problem with its own message there.
//
// It cites no issue. It used to point at #34, which is closed and says GitLab
// and GitHub support landed -- the opposite of what the reader is being told
// (#146). A refusal should name what is missing, and point at an issue only
// while that issue is open.
func UnimplementedKindErr(s config.Source) error {
	return fmt.Errorf("source %q is kind %q, which no client implements", s.Name, s.Kind)
}
