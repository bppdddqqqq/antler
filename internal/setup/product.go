// Package setup is `antler setup` without a terminal and without cobra: the
// products a person names, the addresses they type, the classifier that asks
// a server which deployment answers there, and the workspace a profile is
// written from. internal/cli drives it, from flags or from the wizard, so the
// two land on identical files (D5).
//
// On screen a workspace is an organisation and a product is a source's kind;
// the words "source", "role" and "contract" are the model's, and this package
// is where the one is turned into the other.
package setup

import (
	"fmt"
	"strings"
)

// Product is what a person says they use. A product's source kind is its own
// string: "jira" is both.
type Product string

const (
	Jira       Product = "jira"
	Confluence Product = "confluence"
	GitHub     Product = "github"
	GitLab     Product = "gitlab"
	Bitbucket  Product = "bitbucket"
)

// Products in the order every list of them is shown in.
var Products = []Product{Jira, Confluence, GitHub, GitLab, Bitbucket}

// GitHubHost and GitLabComHost are the two SaaS hosts a person never types
// (A2): GitHub is always github.com's API host, and gitlab.com is the GitLab
// a person means without an address.
const (
	GitHubHost    = "api.github.com"
	GitLabComHost = "gitlab.com"
)

// ParseProduct reads a product name, in any case.
func ParseProduct(s string) (Product, error) {
	p := Product(strings.ToLower(strings.TrimSpace(s)))
	for _, q := range Products {
		if p == q {
			return p, nil
		}
	}
	return "", fmt.Errorf("%q is not a product antler setup connects: jira, confluence, github, gitlab or bitbucket", s)
}

// CodeHost is whether the product fills the code role: GitHub, GitLab and
// Bitbucket. A workspace has at most one (A1).
func (p Product) CodeHost() bool {
	return p == GitHub || p == GitLab || p == Bitbucket
}

// Name is the product as a person writes it.
func (p Product) Name() string {
	switch p {
	case Jira:
		return "Jira"
	case Confluence:
		return "Confluence"
	case GitHub:
		return "GitHub"
	case GitLab:
		return "GitLab"
	case Bitbucket:
		return "Bitbucket"
	}
	return string(p)
}

// ContractFor is the contract a detected or declared deployment of p is held
// to (A7: a source setup writes always pins one). Jira and Confluence take
// "cloud" or "dc"; a code host has one contract each and ignores deployment.
// Bitbucket Cloud and GitHub Enterprise Server are not here: neither has a
// contract that fills a role (A2).
func ContractFor(p Product, deployment string) (string, error) {
	switch p {
	case Jira, Confluence:
		switch deployment {
		case "cloud":
			return string(p) + "-cloud", nil
		case "dc":
			if p == Jira {
				return "jira-dc-11", nil
			}
			return "confluence-dc-10", nil
		}
		return "", fmt.Errorf("%s is Atlassian Cloud (cloud) or your company's own server (dc), not %q", p.Name(), deployment)
	case Bitbucket:
		return "bitbucket-dc-10", nil
	case GitHub:
		return "github-saas-v3", nil
	case GitLab:
		return "gitlab-saas-v4", nil
	}
	return "", fmt.Errorf("%q is not a product antler setup connects", p)
}

// deploymentOf is the deployment a contract this package names declares, as
// the contract table spells it.
func deploymentOf(contract string) string {
	switch contract {
	case "jira-cloud", "confluence-cloud":
		return "cloud"
	case "github-saas-v3", "gitlab-saas-v4":
		return "saas"
	}
	return "dc"
}
