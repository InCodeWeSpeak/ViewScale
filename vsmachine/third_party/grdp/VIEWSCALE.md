# grdp, modified for ViewScale

This is github.com/nakagami/grdp v0.9.12 (GPL-3.0, see LICENSE), copied here
and modified by the ViewScale authors on 2026-11-21. vsmachine uses it through
a `replace` line in `vsmachine/go.mod`. Test files, test data and the example
program are left out of the copy; nothing else was removed.

## Changes

- Fast-path input carries its event count in fpInputHeader's numEvents bits
  instead of the optional byte after the length
  (`protocol/pdu/pdu.go` `sendFastPathInputEvents`, `protocol/tpkt/tpkt.go`
  `SendFastPath`, documented on `core.FastPathSender`). Both forms are valid
  RDP, and FreeRDP sends this one. xrdp 0.9 (Ubuntu 24.04 ships 0.9.24) checks
  for 8 bytes before reading the optional byte, so it dropped the connection on
  any shorter PDU, which every single key event is.

Each change is marked with a "ViewScale:" comment. When upstream takes the
fix, this copy and the `replace` line go.
