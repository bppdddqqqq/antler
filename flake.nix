{
  description = "antler: tickets, pull requests, diffs and wiki pages from the command line";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

  outputs =
    { self, nixpkgs }:
    let
      # The platforms the release archives cover, less Windows, which is not
      # a Nix platform, and Intel macOS, which nixpkgs dropped in 26.11.
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
      forEachSystem = f: nixpkgs.lib.genAttrs systems (system: f system nixpkgs.legacyPackages.${system});
    in
    {
      packages = forEachSystem (
        system: pkgs: {
          antler = pkgs.callPackage ./nix/package.nix { };
          default = self.packages.${system}.antler;
        }
      );

      overlays.default = final: _prev: { antler = final.callPackage ./nix/package.nix { }; };

      # `nix flake check` builds the package, which runs the Go suite and then
      # the installed binary and its plugin (nix/package.nix).
      checks = forEachSystem (system: _pkgs: { inherit (self.packages.${system}) antler; });
    };
}
