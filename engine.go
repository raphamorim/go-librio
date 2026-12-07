package librio

// op is a function of vt/src/lib.rs. The order is that of vt/src/native.rs.
type op uint32

const (
	opNew op = iota
	opEvents
	opFeed
	opText
	opPaste
	opPasteIsSafe
	opKey
	opMouseButton
	opMouseMotion
	opScrollWheel
	opScroll
	opSetFocus
	opSetAltIsMeta
	opSetGraphemeClustering
	opResize
	opModeBits
	opSelectionBegin
	opSelectionUpdate
	opSelectionClear
	opSelectionText
	opDump
	opSerialize
	opWorkingDir
	opSearch
	opUrlAt
	opFrame
	opImages
	opImageRGBA
	opScreenText
	opCount
)
