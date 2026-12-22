(module
  (import "cm32p2|_ex_kjanat:git-remote-refs/git" "remote_new" (func $new (param i32) (result i32)))
  (memory (export "cm32p2_memory") 1)
  ;; Scratch space for the constructor URL or the empty discovery response.
  (func (export "cm32p2_realloc") (param i32 i32 i32 i32) (result i32) i32.const 128)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[constructor]remote") (param i32 i32) (result i32)
    (i32.store (i32.const 4) (call $new (i32.const 1)))
    (i32.const 0))
  (func (export "cm32p2|kjanat:git-remote-refs/git|remote_dtor") (param i32))

  ;; Return ok(2). The result tag is valid, but object-format only permits 0 and 1.
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.object-format") (param i32) (result i32)
    (i32.store8 (i32.const 20) (i32.const 2))
    (i32.const 16))

  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.discovery-request") (param i32) (result i32)
    ;; GET with a static URL, no headers and no body. The test intercepts the request.
    (i32.store (i32.const 36) (i32.const 512))
    (i32.store (i32.const 40) (i32.const 24))
    (i32.const 32))
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.push-discovery") (param i32 i32 i32))
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.push-list") (param i32 i32 i32) (result i32) unreachable)
  (data (i32.const 512) "https://example.com/repo")
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.accept-discovery") (param i32 i32 i32 i32 i32 i32 i32) (result i32)
    (i32.const 80)) ;; ok(())

  (func (export "cm32p2|kjanat:git-remote-refs/git|fetch-decoder_dtor") (param i32))
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]fetch-decoder.push") (param i32 i32 i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]fetch-decoder.finish") (param i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.begin-fetch") (param i32 i32 i32 i32 i32 i32 i32) (result i32) unreachable)
  ;; Satisfy the rest of the WIT contract so LoadRuntime checks the actual interface.
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.advertisement") (param i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.list-request") (param i32 i32 i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.accept-list") (param i32 i32 i32 i32 i32 i32 i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.refs") (param i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.resolve") (param i32 i32 i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.fetch-request") (param i32 i32 i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|[method]remote.accept-fetch") (param i32 i32 i32 i32 i32 i32 i32 i32 i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|candidates") (param i32 i32) (result i32) unreachable)
  (func (export "cm32p2|kjanat:git-remote-refs/git|parse-advertisement") (param i32 i32) (result i32) unreachable))
