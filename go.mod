module github.com/kjanat/git-remote-refs

go 1.27.0

toolchain go1.27.5

ignore (
	./node_modules
	./target
)

// The repository tags before v0.7.0 contain no Go package at the repository root.
retract [v0.0.0, v0.6.2]
