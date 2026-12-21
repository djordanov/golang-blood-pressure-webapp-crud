nix build .#bpo-container
podman load < result
podman tag localhost/bpo-container docker.io/damianjordanov/djordanov:bpo-container
podman push docker.io/damianjordanov/djordanov:bpo-container
