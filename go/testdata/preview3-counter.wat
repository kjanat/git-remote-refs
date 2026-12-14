(component
  (import "wasi:clocks/monotonic-clock@0.3.0" (instance $clock
    (export "wait-for" (func async (param "how-long" u64)))))
  (core func $wait (canon lower (func $clock "wait-for")))
  (canon task.return (result u32) (core func $done))
  (core module $counter
    (import "" "wait" (func $wait (param i64)))
    (import "" "done" (func $done (param i32)))
    (global $n (mut i32) (i32.const 0))
    (func (export "next")
      (call $wait (i64.const 1))
      (global.set $n (i32.add (global.get $n) (i32.const 1)))
      (call $done (global.get $n))))
  (core instance $guest (instantiate $counter (with "" (instance
    (export "wait" (func $wait))
    (export "done" (func $done))))))
  (func (export "next") async (result u32) (canon lift (core func $guest "next") async)))
