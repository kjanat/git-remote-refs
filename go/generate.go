package gitremoterefs

//go:generate bash sync-shared.sh
//go:generate wacogo-witgen generate --format gofumpt -w kjanat:git-remote-refs/host -o ./internal -p github.com/kjanat/git-remote-refs/go/internal ../bindings/component/wit/world.wit
//go:generate sh -c "wasm-tools component embed --dummy --world host ../bindings/component/wit/world.wit | wasm-tools component new | wasm-tools strip --all -o git-host.wasm"
