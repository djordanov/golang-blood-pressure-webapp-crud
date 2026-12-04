{
  description = "A simple blood pressure CRUD web app in Golang";

  inputs.nixpkgs.url = "nixpkgs/nixos-26.05";

  outputs = { self, nixpkgs, ... }:
    let
      # Build for the machine evaluating the flake (x86_64-linux, aarch64-linux, darwin, ...).
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f system);
      # Rebuild Go tools with the same Go version the project uses,
      # instead of nixpkgs' default (older) Go.
      # gopls/govulncheck take `buildGoLatestModule`; gotools/go-tools/delve take `buildGoModule`.
      goToolsOverlay = final: prev: {
        gopls = prev.gopls.override {
          buildGoLatestModule = prev.buildGo127Module;
        };
        govulncheck = prev.govulncheck.override {
          buildGoLatestModule = prev.buildGo127Module;
        };
        gotools = prev.gotools.override {
          buildGoModule = prev.buildGo127Module;
        };
        go-tools = (prev.go-tools.override {
          buildGoModule = prev.buildGo127Module;
        }).overrideAttrs { doCheck = false; };  # test suite lags new Go releases
        delve = (prev.delve.override {
          buildGoModule = prev.buildGo127Module;
        }).overrideAttrs { doCheck = false; };
      };
    in
    {
      packages = forAllSystems (system:
      let pkgs = nixpkgs.legacyPackages.${system}.extend goToolsOverlay; in {
        bpo = pkgs.buildGoModule.override { go = pkgs.go_1_27; } {
          pname = "bpo";
          version = "0.2.0";
          src = ./.;
          vendorHash = "sha256-q+N2mJOfiGX6pxDRUoumHYSaWBHrdGyi7/MrlxzYils=" ;
        };
        bpo-container = pkgs.dockerTools.buildImage {
          name = "bpo-container";
          tag = "latest";
          copyToRoot = pkgs.buildEnv {
            name = "image-root";
            paths = [
              self.packages.${system}.bpo
              pkgs.cacert
            ];
          };
          config = {
            Cmd = [ "${self.packages.${system}.bpo}/bin/bpo"];
            ExposedPorts = { "8080/tcp" = {}; };
          };
        };

        default = self.packages.${system}.bpo;
      });

      devShells = forAllSystems (system:
      let pkgs = nixpkgs.legacyPackages.${system}.extend goToolsOverlay; in {
        default = pkgs.mkShell {
          packages = with pkgs; [ go_1_27 sqlc gopls gotools go-tools delve govulncheck air postgresql ];
          shellHook = "echo 'Entered Flake'";
        };
      });
    };
}
