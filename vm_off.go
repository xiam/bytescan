//go:build !bytescan_vm

package bytescan

// vmByDefault is the setting at the start of the program of the switch that
// forces the VM (matcher.UseVM of package exp/matcher). Without the build tag
// bytescan_vm, a scanner uses a generated matcher when it has one
// (docs/specs/production-mode.md, "Turning it off"). The build with the tag
// uses vm_on.go instead.
const vmByDefault = false
