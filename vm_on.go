//go:build bytescan_vm

package bytescan

// vmByDefault is the setting at the start of the program of the switch that
// forces the VM (matcher.UseVM of package exp/matcher). The build tag
// bytescan_vm forces the VM (docs/specs/production-mode.md, "Turning it off";
// owner decision, 2026-12-06). The generated matchers are still compiled, and
// matcher.UseVM(false) lets a test use them.
const vmByDefault = true
