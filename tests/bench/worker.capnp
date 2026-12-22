using Workerd = import "/workerd/workerd.capnp";

const config :Workerd.Config = (
  services = [
    (name = "main", worker = (
      compatibilityDate = "COMPATIBILITY_DATE",
      bindings = [(name = "HTTP", service = "fixtures")],
      modules = [
        (name = "worker.js", esModule = embed "worker.js"),
        (name = "run.mjs", esModule = embed "run.mjs"),
        (name = "dist/workerd.js", esModule = embed "dist/workerd.js"),
        (name = "dist/client.js", esModule = embed "dist/client.js"),
        (name = "dist/host.js", esModule = embed "dist/host.js"),
        (name = "dist/wasm/git_remote_refs_wasm.js",
          esModule = embed "dist/wasm/git_remote_refs_wasm.js"),
        (name = "dist/wasm/git_remote_refs_wasm_bg.wasm",
          wasm = embed "dist/wasm/git_remote_refs_wasm_bg.wasm")
      ]
    )),
    (name = "fixtures", external = (address = "127.0.0.1:HTTP_PORT", http = ()))
  ],
  sockets = [(name = "http", address = "127.0.0.1:WORKER_PORT", http = (), service = "main")]
);
