# antler built from this tree: the binary, the example profiles `antler setup`
# offers, shell completions, and the Claude Code plugin under share/antler.
# flake.nix calls it; outside a flake, `pkgs.callPackage ./nix/package.nix { }`.
{
  lib,
  buildGoModule,
  installShellFiles,
  git,
  versionCheckHook,
}:

let
  # internal/version.Number is the one place the version is written, so it is
  # read here rather than written a second time (tests/test_nix_package.py).
  version = lib.pipe ../internal/version/version.go [
    builtins.readFile
    (lib.splitString "\n")
    (map (builtins.match ''const Number = "([0-9]+\.[0-9]+\.[0-9]+)"''))
    (lib.findFirst (m: m != null) (
      throw "nix/package.nix: internal/version/version.go has no `const Number`"
    ))
    builtins.head
  ];
in
buildGoModule {
  pname = "antler";
  inherit version;

  src = lib.cleanSource ../.;

  # The hash of the modules go.sum names: it moves whenever go.sum does, and
  # only a Nix build can take it. Set lib.fakeHash, build, and copy the hash
  # the mismatch reports; then record the new go.sum's sha256 below, which
  # tests/test_nix_package.py compares with go.sum.
  # vendorHash was taken from the go.sum whose sha256 is f5533f9052955aae25e4fc9af41f4470a099b8f5fdcdbb0c38551268c0cbf3ef
  vendorHash = "sha256-EnY4mIJ00dRSRLb8dd1z6eMK+ixVQ9yttAKhKKiyyRE=";

  # One static binary, as dev/dist.sh builds a release; -trimpath is
  # buildGoModule's own default.
  env.CGO_ENABLED = 0;

  nativeBuildInputs = [ installShellFiles ];

  # The whole Go suite runs as the check. Its git tests skip without git, so
  # git is here to make them run rather than pass by skipping.
  nativeCheckInputs = [ git ];

  postInstall = ''
    installShellCompletion --cmd antler \
      --bash completions/antler.bash \
      --fish completions/antler.fish \
      --zsh completions/antler.zsh

    # antler setup's "Start from an example" reads examples/profiles one
    # directory above the binary's real path: here, as in the Homebrew keg.
    cp -R examples "$out/examples"

    # The Claude Code plugin, laid out as the repository is, so share/antler is
    # a marketplace root (marketplace.json's source is ./). bin/antler is the
    # last place the MCP launcher and the write guard look, after
    # $ANTLER_WRITE_GUARD_BIN and PATH: the plugin finds this antler even when
    # PATH does not. It is a script rather than a link because Claude Code
    # copies a plugin into its own cache and leaves symlinks out of the copy.
    mkdir -p "$out/share/antler/bin"
    cp -R .claude-plugin hooks skills mod "$out/share/antler/"
    printf '#!/bin/sh\nexec %s "$@"\n' "$out/bin/antler" > "$out/share/antler/bin/antler"
    chmod +x "$out/share/antler/bin/antler"
  '';

  nativeInstallCheckInputs = [ versionCheckHook ];
  doInstallCheck = true;
  versionCheckProgramArg = "--version";

  # The write guard, from the plugin tree with nothing of antler's on PATH,
  # passes an antler read: it found share/antler/bin/antler and asked it. With
  # no antler to ask, it blocks every call that mentions antler (exit 2).
  postInstallCheck = ''
    printf '%s' '{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"antler --version"}}' |
      HOME="$TMPDIR" CLAUDE_PLUGIN_ROOT="$out/share/antler" "$out/share/antler/hooks/antler-write-guard"
  '';

  meta = {
    description = "Tickets, pull requests and wiki pages from the terminal";
    homepage = "https://github.com/bppdddqqqq/antler";
    changelog = "https://github.com/bppdddqqqq/antler/blob/master/CHANGELOG.md";
    license = lib.licenses.asl20;
    mainProgram = "antler";
  };
}
