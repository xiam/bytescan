//go:build !bytescan_vm

package core_test

// tagForcesVM reports that the test binary was built with the tag bytescan_vm,
// which forces the VM when the program starts.
const tagForcesVM = false
