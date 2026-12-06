// Package pack reads an Antler pack: a directory of organisation and project
// material installed from git or from a downloaded archive into
// ~/.config/antler/packs/<name>/, both routes producing the same tree.
//
// This file's siblings are the parts that need no network and no git: the
// manifest a pack declares itself with, the semver its version is, and the
// extraction of a .zip or .tar.gz -- standard library only, because a pack
// is configuration and reading one must not grow the dependency table.
package pack
