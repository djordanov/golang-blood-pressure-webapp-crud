{
  description = "A simple blood pressure CRUD web app in Golang";

  inputs.nixpkgs.url = "nixpkgs/nixos-26.11";

  outputs = { self, nixpkgs, ... }:
    let
      # Build for the machine evaluating the flake (x86_64-linux, aarch64-linux, darwin, ...).
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f system);
    in
    {
      packages = forAllSystems (system:
      let pkgs = nixpkgs.legacyPackages.${system}; in {
        bpo = pkgs.buildGoModule {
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
      let pkgs = nixpkgs.legacyPackages.${system}; in {
        default = pkgs.mkShell {
          packages = with pkgs; [ go sqlc gopls gotools go-tools delve govulncheck renovate air postgresql ];
          shellHook = "echo 'Entered Flake'";
        };
      });
    };
}
