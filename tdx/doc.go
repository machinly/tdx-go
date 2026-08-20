// Package tdx provides a typed, concurrent Go client for the TongDaXin
// TPythClient DLL interface.
//
// A Client manages a fixed pool of isolated worker processes. Each worker owns
// one DLL connection and one run_id and executes at most one native call at a
// time. Stateful formula, subscription, and account workflows use a Session
// lease so consecutive calls stay on the same run_id.
package tdx

const (
	// Version is the tdx-go SDK version and follows the translated tqcenter.py
	// source version.
	Version = "1.0.16"
	// TDXTerminalVersion is the TongDaXin terminal release against which this
	// package and the standalone worker were validated.
	TDXTerminalVersion = "7.73"
	// TQCenterVersion is the Python surface translated by this package.
	TQCenterVersion = "1.0.16"
	// TQCenterSHA256 locks the exact supplier wrapper used to build the
	// capability catalog and contract fixtures.
	TQCenterSHA256 = "db98c64bf7e5ecf082c96dae20256fba61d938443e864c624bacb321f118cf1a"
)
