package rdpgfx

import (
	"encoding/binary"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/nakagami/grdp/plugin"
)

// regionPool reuses byte slices for progressive codec rectangle extraction,
// avoiding per-rectangle allocations that cause GC pressure.
var regionPool = sync.Pool{
	New: func() any { return []byte(nil) },
}

const (
	ChannelName = plugin.RDPGFX_DVC_CHANNEL_NAME
)

// suspendFrameAcknowledge is the queueDepth value defined in MS-RDPEGFX
// 2.2.2.8 that instructs the server to suspend sending new frames until
// the client sends a subsequent FRAME_ACKNOWLEDGE with a different value.
const suspendFrameAcknowledge uint32 = 0xFFFFFFFF

// RDPGFX Command IDs (MS-RDPEGFX 2.2.2)
const (
	cmdidWireToSurface1             uint16 = 0x0001
	cmdidWireToSurface2             uint16 = 0x0002
	cmdidDeleteEncodingContext      uint16 = 0x0003
	cmdidSolidFill                  uint16 = 0x0004
	cmdidSurfaceToSurface           uint16 = 0x0005
	cmdidSurfaceToCache             uint16 = 0x0006
	cmdidCacheToSurface             uint16 = 0x0007
	cmdidEvictCacheEntry            uint16 = 0x0008
	cmdidCreateSurface              uint16 = 0x0009
	cmdidDeleteSurface              uint16 = 0x000A
	cmdidStartFrame                 uint16 = 0x000B
	cmdidEndFrame                   uint16 = 0x000C
	cmdidFrameAcknowledge           uint16 = 0x000D
	cmdidResetGraphics              uint16 = 0x000E
	cmdidMapSurfaceToOutput         uint16 = 0x000F
	cmdidCacheImportOffer           uint16 = 0x0010
	cmdidCacheImportReply           uint16 = 0x0011
	cmdidCapsAdvertise              uint16 = 0x0012
	cmdidCapsConfirm                uint16 = 0x0013
	cmdidMapSurfaceToScaledOutput   uint16 = 0x0015
	cmdidMapSurfaceToScaledWindow   uint16 = 0x0016
	cmdidMapSurfaceToScaledOutputV2 uint16 = 0x0017 // v10.6+
	cmdidMapSurfaceToWindow         uint16 = 0x0018
)

// Pixel Formats
const (
	pixelFormatXRGB8888 uint8 = 0x20
	pixelFormatARGB8888 uint8 = 0x21
)

// Codec IDs (MS-RDPEGFX 2.2.2.1 / FreeRDP rdpgfx.h)
const (
	codecUncompressed uint16 = 0x0000
	codecCaVideo      uint16 = 0x0003 // RDPGFX_CODECID_CAVIDEO (RemoteFX tiles)
	codecPlanar       uint16 = 0x0004
	codecClearCodec   uint16 = 0x0008
	codecProgressive  uint16 = 0x0009
)

// Capability versions and flags
const (
	capVersion8        uint32 = 0x00080004
	capFlagThinClient  uint32 = 0x00000001
	capFlagSmallCache  uint32 = 0x00000002
	capFlagAVCDisabled uint32 = 0x00000020 // v10+: disable AVC
)

const headerSize = 8

// BitmapUpdate represents a rendered bitmap region.
//
// Lifecycle: Data is borrowed from an internal buffer pool and is only
// valid for the duration of the synchronous onBitmap callback.  After the
// callback returns, the slice may be returned to the pool and overwritten
// by subsequent updates.  Callers that need to retain the pixels (e.g. to
// hand them to an asynchronous paint goroutine) MUST copy the bytes
// before the callback returns.
type BitmapUpdate struct {
	DestLeft, DestTop, DestRight, DestBottom int
	Width, Height                            int
	Bpp                                      int    // bytes per pixel (always 4)
	Data                                     []byte // BGRA pixel data - see lifecycle note above
}

// bitmapBufPool reuses BGRA byte slices used to back BitmapUpdate.Data.
// Buffers are acquired with acquireBitmapBuf, handed to the onBitmap
// callback, and released with releaseBitmapBuf once the (synchronous)
// callback returns.  This eliminates per-rectangle allocations on the
// hot CaVideo partial-blit paths.
var bitmapBufPool = sync.Pool{
	New: func() any { return []byte(nil) },
}

// decodePkt is the message type for the async decode channel.
// pooled is true when data was acquired from bitmapBufPool; the receiver
// must call releaseBitmapBuf(data) after processing.
type decodePkt struct {
	data   []byte
	pooled bool
}

func acquireBitmapBuf(size int) []byte {
	if size <= 0 {
		return nil
	}
	b := bitmapBufPool.Get().([]byte)
	if cap(b) < size {
		return make([]byte, size)
	}
	return b[:size]
}

func releaseBitmapBuf(b []byte) {
	if b == nil {
		return
	}
	//nolint:staticcheck // intentional pool of byte slices
	bitmapBufPool.Put(b[:cap(b)])
}

// emitAndReleaseUpdates calls the onBitmap callback and then returns the
// pooled Data buffers of the supplied updates back to bitmapBufPool.  All
// updates passed in must have Data acquired via acquireBitmapBuf.
func (g *GfxHandler) emitAndReleaseUpdates(updates []BitmapUpdate) {
	if g.onBitmap != nil && len(updates) > 0 {
		g.onBitmap(updates)
	}
	for i := range updates {
		releaseBitmapBuf(updates[i].Data)
		updates[i].Data = nil
	}
}

type surface struct {
	width, height uint16
	format        uint8
	data          []byte // BGRA, 4 bytes per pixel
	outputX       uint32
	outputY       uint32
	mapped        bool
}

type vBarEntry struct {
	pixels []uint32
}

type clearCodecCtx struct {
	vBarStorage      []vBarEntry
	shortVBarStorage []vBarEntry
	glyphStorage     map[uint16][]byte
	vBarCursor       int
	shortVBarCursor  int
}

func newClearCodecCtx() *clearCodecCtx {
	return &clearCodecCtx{
		vBarStorage:      make([]vBarEntry, 32768),
		shortVBarStorage: make([]vBarEntry, 16384),
		glyphStorage:     make(map[uint16][]byte),
	}
}

func (ctx *clearCodecCtx) Reset() {
	ctx.vBarStorage = make([]vBarEntry, 32768)
	ctx.shortVBarStorage = make([]vBarEntry, 16384)
	ctx.glyphStorage = make(map[uint16][]byte)
	ctx.vBarCursor = 0
	ctx.shortVBarCursor = 0
}

func (ctx *clearCodecCtx) resetVBar() {
	ctx.vBarStorage = make([]vBarEntry, 32768)
	ctx.shortVBarStorage = make([]vBarEntry, 16384)
	ctx.vBarCursor = 0
	ctx.shortVBarCursor = 0
}

type cacheEntry struct {
	data          []byte // BGRA pixel data
	width, height int
}

// GfxHandler implements the RDPGFX (MS-RDPEGFX) protocol.
type GfxHandler struct {
	// resetGraphicsFn is told the size of the output each RESET_GRAPHICS
	// gives. ViewScale.
	resetGraphicsFn func(width, height int)

	surfaces     map[uint16]*surface
	cacheEntries map[uint16]cacheEntry
	clearCtx     *clearCodecCtx
	zgfx         *zgfxContext
	rfx          *rfxDecoder
	progressive  *rfxProgressiveDecoder
	// framesDecoded is accessed from both read and decode goroutines.
	framesDecoded atomic.Uint32
	sendFn        func(data []byte)
	onBitmap      func([]BitmapUpdate)
	// decodeCh receives decompressed PDU data for asynchronous decode.
	decodeCh chan decodePkt
	// ackCh is a buffered channel of serialized ACK PDUs.  Every
	// EndFrame ACK is enqueued here and the writeLoop goroutine sends
	// each one to the server.  The server tracks outstanding frames
	// individually, so skipping ACKs causes it to stop sending.
	ackCh chan []byte
	// doneCh is closed by Close() to signal decodeLoop and writeLoop to exit.
	doneCh    chan struct{}
	closeOnce sync.Once
	// queueDepthHint is a minimum queueDepth to report in FRAME_ACKNOWLEDGE
	// PDUs.  A higher value makes the server believe the client has a larger
	// decode backlog, causing it to slow down or reduce encoding quality.
	// 0 means "report the real queue length" (default, no throttling).
	// See SetQueueDepthHint.
	queueDepthHint atomic.Uint32
	// singleUpdate is a pre-allocated one-element slice reused by emitBitmap
	// and emitBitmapPooled to avoid a heap allocation on every BGRA frame.
	// Safe: all emitBitmap* calls run on the single decode goroutine.
	singleUpdate [1]BitmapUpdate
	// updatesBuf is a pre-allocated slice reused by emitCaVideoRects and
	// to avoid make() on every multi-region frame.
	// Safe: it runs on the single decode goroutine.
	updatesBuf []BitmapUpdate
}

// NewGfxHandler creates a new RDPGFX handler.
func NewGfxHandler(onBitmap func([]BitmapUpdate)) *GfxHandler {
	g := &GfxHandler{
		surfaces:     make(map[uint16]*surface),
		cacheEntries: make(map[uint16]cacheEntry),
		clearCtx:     newClearCodecCtx(),
		zgfx:         newZgfxContext(),
		rfx:          newRfxDecoder(),
		progressive:  newRfxProgressiveDecoder(),
		onBitmap:     onBitmap,
		decodeCh:     make(chan decodePkt, 1024),
		ackCh:        make(chan []byte, 512),
		doneCh:       make(chan struct{}),
	}
	go g.decodeLoop()
	go g.writeLoop()
	return g
}

// Close shuts down the GfxHandler's background goroutines.
// Safe to call multiple times; subsequent calls are no-ops.
func (g *GfxHandler) Close() {
	g.closeOnce.Do(func() { close(g.doneCh) })
}

// SetSendFunc sets the function used to send RDPGFX responses via DVC.
func (g *GfxHandler) SetSendFunc(fn func([]byte)) {
	g.sendFn = fn
}

// OnChannelCreated is called after the DVC CREATE_RSP has been sent.
// It sends CAPS_ADVERTISE to the server to initiate the RDPGFX pipeline.
func (g *GfxHandler) OnChannelCreated() {
	g.sendCapsAdvertise()
}

// sendCapsAdvertise sends RDPGFX_CAPS_ADVERTISE_PDU to the server.
// The client must advertise its capabilities before the server will
// send any graphics data (MS-RDPEGFX 2.2.3.1).
func (g *GfxHandler) sendCapsAdvertise() {
	p := pduBufPool.Get().([]byte)[:0]
	defer pduBufPool.Put(p[:0])

	// Only v8.0, with flags that make servers refuse the RDPGFX channel and
	// fall back to surface bitmap commands (NSCodec / RemoteFX).
	p = binary.LittleEndian.AppendUint16(p, 1) // capsSetCount
	p = binary.LittleEndian.AppendUint32(p, capVersion8)
	p = binary.LittleEndian.AppendUint32(p, 4) // capsDataLength
	p = binary.LittleEndian.AppendUint32(p, capFlagThinClient|capFlagSmallCache|capFlagAVCDisabled)
	g.sendPdu(cmdidCapsAdvertise, p)
	slog.Debug("RDPGFX: sent CAPS_ADVERTISE (v8.0)")
}

// ZGFX segment descriptors (MS-RDPEGFX 2.2.4)
const (
	zgfxSingle    = 0xE0
	zgfxMultipart = 0xE1

	zgfxCompressedRDP8 = 0x04
)

// Process handles a complete RDPGFX payload (may contain multiple PDUs).
// Data arrives wrapped in ZGFX (RDP8 Bulk Compression) segments (MS-RDPEGFX 2.2.4).
//
// Called on the network read goroutine.  Decompression happens here;
// the decompressed payload is then queued for asynchronous processing
// (including frame ACKs and decode) on the decode goroutine.
// This keeps the read goroutine free from any socket.Write calls that
// could cause TCP deadlock when both sides try to write simultaneously.
func (g *GfxHandler) Process(data []byte) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("RDPGFX: panic in Process", "err", r)
		}
	}()
	if len(data) < 1 {
		return
	}

	var decompressed []byte
	var decompPooled bool

	descriptor := data[0]
	switch descriptor {
	case zgfxSingle:
		if len(data) < 2 {
			return
		}
		decompressed, decompPooled = g.decompressSegment(data[1:])
	case zgfxMultipart:
		decompressed, decompPooled = g.decompressMultipart(data[1:])
	default:
		slog.Warn("RDPGFX: unknown ZGFX descriptor", "descriptor", descriptor)
		decompressed = data
	}

	if len(decompressed) == 0 {
		return
	}

	// decompressSegment / decompressMultipart already return owned
	// buffers (freshly allocated or copied from input) so we can hand
	// the slice directly to the async decode goroutine.
	pkt := decodePkt{data: decompressed, pooled: decompPooled}
	select {
	case g.decodeCh <- pkt:
	default:
		// Channel full - video decode is dropped, but we must still
		// ACK any EndFrame PDUs so the server's outstanding-frame
		// count stays accurate and it keeps sending.
		slog.Warn("RDPGFX: decodeCh full, dropping frame (ACKs preserved)", "queueCap", cap(g.decodeCh))
		g.ackDroppedFrames(pkt)
	}
}

// ackDroppedFrames scans decompressed PDU data for EndFrame commands
// and sends ACKs for them.  Called on the read goroutine when decodeCh
// is full and the message is being dropped.  Without this, dropped
// EndFrames would leave the server's outstanding-frame count stuck,
// eventually causing it to stop sending entirely.
//
// queueDepth is set to suspendFrameAcknowledge (0xFFFFFFFF) so the
// server suspends sending new frames.  As the decodeLoop drains the
// existing queue and sends ACKs with lower queueDepth values, the server
// will automatically resume (MS-RDPEGFX 2.2.2.8).
func (g *GfxHandler) ackDroppedFrames(pkt decodePkt) {
	data := pkt.data
	defer func() {
		if pkt.pooled {
			releaseBitmapBuf(data)
		}
	}()
	for offset := 0; offset+headerSize <= len(data); {
		cmdId := binary.LittleEndian.Uint16(data[offset:])
		pduLength := binary.LittleEndian.Uint32(data[offset+4:])
		if pduLength < uint32(headerSize) || int(pduLength) > len(data)-offset {
			break
		}
		if cmdId == cmdidEndFrame {
			pduData := data[offset+headerSize : offset+int(pduLength)]
			if len(pduData) >= 4 {
				g.sendFrameAck(binary.LittleEndian.Uint32(pduData), suspendFrameAcknowledge)
			}
		}
		offset += int(pduLength)
	}
}

// decompressSegment handles a single ZGFX segment (after the descriptor byte).
// First byte is RDP8_BULK_ENCODED_DATA header:
//
//	bits 0-3: compression type (0x04 = RDP8)
//	bit 5: PACKET_COMPRESSED (0x20)
//
// Always returns pooled=true: the returned slice was acquired from
// bitmapBufPool (directly or via Decompress) and must be released with
// releaseBitmapBuf once the caller is done with it.
func (g *GfxHandler) decompressSegment(seg []byte) ([]byte, bool) {
	if len(seg) < 1 {
		return nil, false
	}
	header := seg[0]
	payload := seg[1:]
	if header&0x20 != 0 {
		// Acquire a pool buffer as the initial backing for Decompress output.
		// Decompress may grow beyond it; the returned slice (not buf) must be
		// released by the caller.  Any over-small buf that gets replaced is
		// abandoned to GC - the pool converges to the right size over time.
		buf := acquireBitmapBuf(len(payload) * 3)
		return g.zgfx.Decompress(payload, buf), true
	}
	g.zgfx.historyWrite(payload)
	// Return a pooled copy: payload aliases the caller's network buffer, which
	// will be reused on the next read. Callers hand the slice off to the async
	// decode goroutine and must own the memory.
	buf := acquireBitmapBuf(len(payload))
	copy(buf, payload)
	return buf, true
}

// decompressMultipart handles ZGFX multipart segments and returns the
// concatenated decompressed data (without processing PDUs).
// Returns a slice acquired from bitmapBufPool; caller must release it.
func (g *GfxHandler) decompressMultipart(data []byte) ([]byte, bool) {
	if len(data) < 6 {
		return nil, false
	}
	// Direct slice indexing - avoids bytes.NewReader and per-field io.ReadFull.
	segCount := binary.LittleEndian.Uint16(data[0:])
	uncompSize := binary.LittleEndian.Uint32(data[2:])
	offset := 6

	// Pre-allocate to the advertised uncompressed size to avoid repeated
	// buffer growths as each segment is appended.
	buf := acquireBitmapBuf(int(uncompSize))
	result := buf[:0]
	for range segCount {
		if offset+4 > len(data) {
			break
		}
		segSize := int(binary.LittleEndian.Uint32(data[offset:]))
		offset += 4
		if offset+segSize > len(data) {
			break
		}
		segData := data[offset : offset+segSize]
		offset += segSize
		raw, rawPooled := g.decompressSegment(segData)
		if raw != nil {
			result = append(result, raw...)
			if rawPooled {
				releaseBitmapBuf(raw)
			}
		}
	}
	if len(result) == 0 {
		releaseBitmapBuf(buf)
		return nil, false
	}
	// If result grew beyond buf, buf was abandoned; result is the new owner.
	return result, true
}

// decodeLoop runs in a dedicated goroutine, reading decompressed PDU data
// from decodeCh and dispatching all processing - including frame ACKs and
// heavy decode work.  Keeping socket.Write calls off the read goroutine
// avoids TCP deadlock (where both sides try to write while neither reads).
// It automatically restarts on panic, unless Close() has been called.
func (g *GfxHandler) decodeLoop() {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("RDPGFX: panic in decodeLoop, restarting", "err", r)
			select {
			case <-g.doneCh:
			default:
				go g.decodeLoop()
			}
		}
	}()
	slog.Debug("RDPGFX: decodeLoop started")
	for {
		select {
		case <-g.doneCh:
			return
		case pkt := <-g.decodeCh:
			g.decodePDUs(pkt.data)
			if pkt.pooled {
				releaseBitmapBuf(pkt.data)
			}
		}
	}
}

// skipHeavyThreshold controls when CaVideo/progressive decode is skipped.
// When the queue has more items than this, heavy decode is skipped to drain
// the backlog quickly.  A small threshold means we decode almost every frame
// during normal playback, only skipping under severe backpressure.
const skipHeavyThreshold = 16

// decodePDUs processes all PDUs in decompressed data.
// Frame ACKs (EndFrame) are ALWAYS processed so the server gets timely
// acknowledgements.  Heavy CaVideo/progressive decode is skipped when
// the queue is significantly backed up.
func (g *GfxHandler) decodePDUs(data []byte) {
	skipHeavy := len(g.decodeCh) > skipHeavyThreshold

	for offset := 0; offset+headerSize <= len(data); {
		cmdId := binary.LittleEndian.Uint16(data[offset:])
		pduLength := binary.LittleEndian.Uint32(data[offset+4:])
		if pduLength < uint32(headerSize) || int(pduLength) > len(data)-offset {
			break
		}
		pduData := data[offset+headerSize : offset+int(pduLength)]
		g.dispatchDecode(cmdId, pduData, skipHeavy)
		offset += int(pduLength)
	}
}

// dispatchDecode routes a single PDU.  When skipHeavy is true, CaVideo
// and progressive decode are skipped to drain the queue quickly.
// EndFrame (frame ACK) is always processed regardless of skipHeavy.
func (g *GfxHandler) dispatchDecode(cmdId uint16, data []byte, skipHeavy bool) {
	slog.Debug("RDPGFX PDU", "cmdId", cmdId, "len", len(data))
	switch cmdId {
	case cmdidCapsConfirm:
		g.onCapsConfirm(data)
	case cmdidResetGraphics:
		g.onResetGraphics(data)
	case cmdidCreateSurface:
		g.onCreateSurface(data)
	case cmdidDeleteSurface:
		g.onDeleteSurface(data)
	case cmdidMapSurfaceToOutput:
		g.onMapSurfaceToOutput(data)
	case cmdidStartFrame:
		// nothing to do
	case cmdidSurfaceToSurface:
		g.onSurfaceToSurface(data)
	case cmdidSurfaceToCache:
		g.onSurfaceToCache(data)
	case cmdidDeleteEncodingContext:
		g.onDeleteEncodingContext(data)
	case cmdidEndFrame:
		g.onEndFrame(data) // always ACK, even when skipHeavy
	case cmdidWireToSurface1:
		g.onWireToSurface1Decode(data, skipHeavy)
	case cmdidWireToSurface2:
		g.onWireToSurface2Decode(data, skipHeavy)
	case cmdidSolidFill:
		g.onSolidFill(data)
	case cmdidCacheToSurface:
		g.onCacheToSurface(data)
	case cmdidEvictCacheEntry:
		g.onEvictCacheEntry(data)
	case cmdidCacheImportOffer:
		g.onCacheImportOffer()
	case cmdidMapSurfaceToWindow, cmdidMapSurfaceToScaledWindow:
		// ignored - we don't support per-window mapping
	case cmdidMapSurfaceToScaledOutput, cmdidMapSurfaceToScaledOutputV2:
		g.onMapSurfaceToScaledOutput(data)
	default:
		slog.Debug("RDPGFX: unhandled cmd", "cmdId", cmdId)
	}
}

// writeLoop runs in a dedicated goroutine.  It reads serialized ACK
// PDUs from ackCh and sends each one via sendFn.  Every ACK must reach
// the server - the server tracks outstanding frames individually and
// stops sending if ACKs are missing.  Automatically restarts on panic,
// unless Close() has been called.
func (g *GfxHandler) writeLoop() {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("RDPGFX: panic in writeLoop, restarting", "err", r)
			select {
			case <-g.doneCh:
				// Shut down; do not restart.
			default:
				go g.writeLoop()
			}
		}
	}()
	for {
		select {
		case <-g.doneCh:
			return
		case pdu := <-g.ackCh:
			if g.sendFn != nil {
				g.sendFn(pdu)
			}
			ackPDUPool.Put(pdu)
		}
	}
}

// sendPdu sends a PDU synchronously.  Used for rare control messages
// (CapsAdvertise, CacheImportReply) that must not be dropped.
// pduBufPool reuses scratch byte slices for assembling outbound PDU frames,
// avoiding per-call heap allocations on the sendPdu hot path.
var pduBufPool = sync.Pool{
	New: func() any { return make([]byte, 0, headerSize+256) },
}

// ackPDUPool reuses the fixed-size 20-byte slices used for FRAME_ACKNOWLEDGE
// PDUs (~60/s during video), eliminating per-frame heap allocations.
var ackPDUPool = sync.Pool{
	New: func() any { return make([]byte, 20) },
}

func (g *GfxHandler) sendPdu(cmdId uint16, payload []byte) {
	if g.sendFn == nil {
		return
	}
	buf := pduBufPool.Get().([]byte)
	buf = buf[:0]
	buf = binary.LittleEndian.AppendUint16(buf, cmdId)
	buf = binary.LittleEndian.AppendUint16(buf, 0) // flags
	buf = binary.LittleEndian.AppendUint32(buf, uint32(headerSize+len(payload)))
	buf = append(buf, payload...)
	g.sendFn(buf)
	pduBufPool.Put(buf[:0])
}

// --- Command Handlers ---

func (g *GfxHandler) onCapsConfirm(data []byte) {
	if len(data) < 12 {
		slog.Debug("RDPGFX: CAPS_CONFIRM received (short)")
		return
	}
	version := binary.LittleEndian.Uint32(data[0:])
	dataLen := binary.LittleEndian.Uint32(data[4:])
	flags := uint32(0)
	if dataLen >= 4 {
		flags = binary.LittleEndian.Uint32(data[8:])
	}
	slog.Debug("RDPGFX: CAPS_CONFIRM", "version", version, "flags", flags)
}

func (g *GfxHandler) onResetGraphics(data []byte) {
	if len(data) < 12 {
		return
	}
	w := binary.LittleEndian.Uint32(data[0:])
	h := binary.LittleEndian.Uint32(data[4:])
	slog.Debug("RDPGFX: RESET_GRAPHICS", "w", w, "h", h)
	g.surfaces = make(map[uint16]*surface)
	g.cacheEntries = make(map[uint16]cacheEntry)
	g.clearCtx = newClearCodecCtx()
	g.framesDecoded.Store(0)
	g.progressive.Reset()
	if g.resetGraphicsFn != nil {
		g.resetGraphicsFn(int(w), int(h))
	}
}

// SetResetGraphicsCallback registers fn to be told the output's size at each
// RESET_GRAPHICS: the desktop's size as the graphics pipeline draws it.
// ViewScale.
func (g *GfxHandler) SetResetGraphicsCallback(fn func(width, height int)) {
	g.resetGraphicsFn = fn
}

func (g *GfxHandler) onDeleteEncodingContext(data []byte) {
	if len(data) < 6 {
		return
	}
	ctxId := binary.LittleEndian.Uint32(data[2:])
	g.progressive.DeleteContext(ctxId)
}

func (g *GfxHandler) onCreateSurface(data []byte) {
	if len(data) < 7 {
		return
	}
	id := binary.LittleEndian.Uint16(data[0:])
	w := binary.LittleEndian.Uint16(data[2:])
	h := binary.LittleEndian.Uint16(data[4:])
	f := data[6]
	slog.Debug("RDPGFX: CREATE_SURFACE", "id", id, "w", w, "h", h)
	g.surfaces[id] = &surface{
		width: w, height: h, format: f,
		data: make([]byte, int(w)*int(h)*4),
	}
}

func (g *GfxHandler) onDeleteSurface(data []byte) {
	if len(data) < 2 {
		return
	}
	id := binary.LittleEndian.Uint16(data)
	delete(g.surfaces, id)
}

func (g *GfxHandler) onMapSurfaceToOutput(data []byte) {
	if len(data) < 12 {
		return
	}
	id := binary.LittleEndian.Uint16(data[0:])
	// data[2:4] = reserved
	ox := binary.LittleEndian.Uint32(data[4:])
	oy := binary.LittleEndian.Uint32(data[8:])
	slog.Debug("RDPGFX: MAP_SURFACE", "id", id, "ox", ox, "oy", oy)
	if s, ok := g.surfaces[id]; ok {
		s.outputX = ox
		s.outputY = oy
		s.mapped = true
	}
}

func (g *GfxHandler) onMapSurfaceToScaledOutput(data []byte) {
	if len(data) < 20 {
		return
	}
	id := binary.LittleEndian.Uint16(data[0:])
	// data[2:4] = reserved
	ox := binary.LittleEndian.Uint32(data[4:])
	oy := binary.LittleEndian.Uint32(data[8:])
	// data[12:16] = targetWidth, data[16:20] = targetHeight (unused)
	slog.Debug("RDPGFX: MAP_SURFACE_SCALED", "id", id, "ox", ox, "oy", oy)
	if s, ok := g.surfaces[id]; ok {
		s.outputX = ox
		s.outputY = oy
		s.mapped = true
	}
}

// sendFrameAck builds and queues a FRAME_ACKNOWLEDGE PDU.
// Safe to call from any goroutine (uses atomic framesDecoded).
// The PDU is serialized directly into a 20-byte slice to avoid
// the two bytes.Buffer allocations the previous implementation required.
//
// queueDepth is reported to the server so it can adjust encoding quality
// and frame rate based on the client's decode backlog.  Pass
// suspendFrameAcknowledge (0xFFFFFFFF) to ask the server to suspend new
// frames until a subsequent ACK with a lower value is received.
func (g *GfxHandler) sendFrameAck(frameId uint32, queueDepth uint32) {
	decoded := g.framesDecoded.Add(1)
	// 8-byte RDPGFX header + 12-byte FRAME_ACKNOWLEDGE payload = 20 bytes.
	pdu := ackPDUPool.Get().([]byte)
	binary.LittleEndian.PutUint16(pdu[0:], cmdidFrameAcknowledge)
	// pdu[2:4] = flags (0) - zero value
	binary.LittleEndian.PutUint16(pdu[2:], 0)
	binary.LittleEndian.PutUint32(pdu[4:], 20) // total PDU length
	binary.LittleEndian.PutUint32(pdu[8:], queueDepth)
	binary.LittleEndian.PutUint32(pdu[12:], frameId)
	binary.LittleEndian.PutUint32(pdu[16:], decoded)
	select {
	case g.ackCh <- pdu:
	default:
		ackPDUPool.Put(pdu)
		slog.Warn("RDPGFX: ackCh full, ACK dropped")
	}
}

func (g *GfxHandler) onEndFrame(data []byte) {
	if len(data) < 4 {
		return
	}
	realDepth := uint32(len(g.decodeCh))
	if hint := g.queueDepthHint.Load(); hint > realDepth {
		realDepth = hint
	}
	g.sendFrameAck(binary.LittleEndian.Uint32(data), realDepth)
}

// SetQueueDepthHint sets a minimum queueDepth to report in FRAME_ACKNOWLEDGE
// PDUs (MS-RDPEGFX 2.2.2.8).  The server uses this value to pace its frame
// rate and encoding quality: a larger value signals that the client's decode
// queue is full, causing the server to slow down or reduce quality.
//
// A hint of 0 (the default) means "report the real queue length".
// Values in the range 10–100 are typical for moderate throttling.
// Use suspendFrameAcknowledge (0xFFFFFFFF) to pause the stream entirely
// (the stream resumes automatically when the hint is cleared).
func (g *GfxHandler) SetQueueDepthHint(depth uint32) {
	g.queueDepthHint.Store(depth)
}

// onWireToSurface1Decode handles RDPGFX_WIRE_TO_SURFACE_PDU_1 (MS-RDPEGFX 2.2.2.1).
func (g *GfxHandler) onWireToSurface1Decode(data []byte, skipHeavy bool) {
	if len(data) < 17 {
		return
	}
	// Parse fixed header fields via direct binary indexing (avoids bytes.NewReader
	// and per-field io.ReadFull overhead on the hot decode path).
	surfId := binary.LittleEndian.Uint16(data[0:])
	codecId := binary.LittleEndian.Uint16(data[2:])
	pixFmt := data[4]
	left := binary.LittleEndian.Uint16(data[5:])
	top := binary.LittleEndian.Uint16(data[7:])
	right := binary.LittleEndian.Uint16(data[9:])
	bottom := binary.LittleEndian.Uint16(data[11:])
	bmpLen := binary.LittleEndian.Uint32(data[13:])
	if int(bmpLen) > len(data)-17 {
		return
	}
	bmpData := data[17 : 17+int(bmpLen)]

	if slog.Default().Enabled(nil, slog.LevelDebug) {
		slog.Debug("RDPGFX: WTS1", "surfId", surfId, "codecId", codecId,
			"w", right-left, "h", bottom-top, "bmpLen", bmpLen)
	}

	w := int(right - left)
	h := int(bottom - top)
	if w <= 0 || h <= 0 {
		return
	}

	s, ok := g.surfaces[surfId]
	if !ok {
		return
	}

	// CaVideo (0x0003) carries RFX tile-encoded data; decode onto the
	// persistent surface buffer like the progressive codec in WTS2.
	if codecId == codecCaVideo {
		if skipHeavy {
			return
		}
		rects := g.rfx.Decode(bmpData, int(left), int(top), s.data, int(s.width), int(s.height))
		g.emitCaVideoRects(s, rects)
		return
	}

	var decoded []byte
	owned := false // true ⇒ decoded buffer is from bitmapBufPool and must be released
	switch codecId {
	case codecUncompressed:
		decoded = decodeUncompressed(bmpData, w, h, pixFmt)
		owned = true
	case codecPlanar:
		decoded = decodePlanar(bmpData, w, h)
		owned = true
	case codecClearCodec:
		decoded = g.clearCtx.decode(bmpData, w, h)
		owned = false
	case codecProgressive:
		if skipHeavy {
			return
		}
		rects := g.progressive.Decode(bmpData, s.data, int(s.width), int(s.height))
		g.emitCaVideoRects(s, rects)
		return
	default:
		slog.Warn("RDPGFX: unsupported codec in WTS1", "codecId", codecId, "surfId", surfId, "w", w, "h", h, "bmpLen", bmpLen)
		return
	}
	if decoded == nil {
		return
	}

	blitToSurface(s, int(left), int(top), w, h, decoded)
	if owned {
		g.emitBitmapPooled(s, int(left), int(top), w, h, decoded)
	} else {
		g.emitBitmap(s, int(left), int(top), w, h, decoded)
	}
}

// onWireToSurface2Decode handles RDPGFX_WIRE_TO_SURFACE_PDU_2 (MS-RDPEGFX 2.2.2.2).
func (g *GfxHandler) onWireToSurface2Decode(data []byte, skipHeavy bool) {
	if len(data) < 13 {
		return
	}
	// Parse fixed header fields via direct binary indexing (avoids bytes.NewReader
	// and per-field io.ReadFull overhead on the hot decode path).
	surfId := binary.LittleEndian.Uint16(data[0:])
	codecId := binary.LittleEndian.Uint16(data[2:])
	codecCtxId := binary.LittleEndian.Uint32(data[4:])
	pixFmt := data[8]
	bmpLen := binary.LittleEndian.Uint32(data[9:])
	if int(bmpLen) > len(data)-13 {
		return
	}
	bmpData := data[13 : 13+int(bmpLen)]

	s, ok := g.surfaces[surfId]
	if !ok {
		return
	}

	w := int(s.width)
	h := int(s.height)

	if slog.Default().Enabled(nil, slog.LevelDebug) {
		slog.Debug("RDPGFX: WTS2", "surfId", surfId, "codecId", codecId,
			"w", w, "h", h, "bmpLen", bmpLen)
	}

	var decoded []byte
	switch codecId {
	case codecUncompressed:
		decoded = decodeUncompressed(bmpData, w, h, pixFmt)
		blitToSurface(s, 0, 0, w, h, decoded)
		g.emitBitmapPooled(s, 0, 0, w, h, decoded)
	case codecPlanar:
		decoded = decodePlanar(bmpData, w, h)
		blitToSurface(s, 0, 0, w, h, decoded)
		g.emitBitmapPooled(s, 0, 0, w, h, decoded)
	case codecClearCodec:
		decoded = g.clearCtx.decode(bmpData, w, h)
		blitToSurface(s, 0, 0, w, h, decoded)
		g.emitBitmap(s, 0, 0, w, h, decoded)
	case codecCaVideo:
		if skipHeavy {
			break // frame drop
		}
		rects := g.rfx.Decode(bmpData, 0, 0, s.data, w, h)
		g.emitCaVideoRects(s, rects)
	case codecProgressive:
		if skipHeavy {
			break // frame drop
		}
		// Decode tiles directly onto the persistent surface buffer.
		rects := g.progressive.Decode(bmpData, s.data, w, h)
		g.emitCaVideoRects(s, rects)
	default:
		slog.Debug("RDPGFX: WTS2 unsupported codec", "codecId", codecId, "ctxId", codecCtxId)
		return
	}
}

func (g *GfxHandler) onSolidFill(data []byte) {
	if len(data) < 8 {
		return
	}
	surfId := binary.LittleEndian.Uint16(data[0:])
	cb := data[2]
	cg := data[3]
	cr := data[4]
	// data[5] = XA (ignored)
	fillCount := binary.LittleEndian.Uint16(data[6:])

	s, ok := g.surfaces[surfId]
	if !ok {
		return
	}

	stride := int(s.width) * 4
	// Pre-compose a single BGRA pixel as a uint32 for one-shot writes.
	pixelU32 := uint32(cb) | uint32(cg)<<8 | uint32(cr)<<16 | uint32(0xFF)<<24

	g.updatesBuf = g.updatesBuf[:0]
	offset := 8
	for range fillCount {
		if offset+8 > len(data) {
			break
		}
		left := binary.LittleEndian.Uint16(data[offset:])
		top := binary.LittleEndian.Uint16(data[offset+2:])
		right := binary.LittleEndian.Uint16(data[offset+4:])
		bottom := binary.LittleEndian.Uint16(data[offset+6:])
		offset += 8
		w := int(right - left)
		h := int(bottom - top)
		if w <= 0 || h <= 0 {
			continue
		}

		// Clamp to surface bounds
		yEnd := min(int(bottom), int(s.height))
		xEnd := min(int(right), int(s.width))

		// Fill the first row with PutUint32 (single 32-bit store per pixel),
		// then replicate it to subsequent rows with copy().
		rowStart := int(top)*stride + int(left)*4
		rowBytes := (xEnd - int(left)) * 4
		if rowStart+rowBytes <= len(s.data) {
			row := s.data[rowStart : rowStart+rowBytes]
			for x := 0; x+4 <= rowBytes; x += 4 {
				binary.LittleEndian.PutUint32(row[x:], pixelU32)
			}
			for y := int(top) + 1; y < yEnd; y++ {
				dst := y*stride + int(left)*4
				if dst+rowBytes <= len(s.data) {
					copy(s.data[dst:dst+rowBytes], row)
				}
			}
		}

		if s.mapped && g.onBitmap != nil {
			// Build fill data: fill first row, then replicate (doubling).
			fillData := acquireBitmapBuf(w * h * 4)
			rowW := w * 4
			for x := 0; x+4 <= rowW; x += 4 {
				binary.LittleEndian.PutUint32(fillData[x:], pixelU32)
			}
			// Doubling copy: O(log h) memmoves instead of h linear copies.
			filled := rowW
			total := rowW * h
			for filled*2 <= total {
				copy(fillData[filled:filled*2], fillData[:filled])
				filled *= 2
			}
			if filled < total {
				copy(fillData[filled:total], fillData[:total-filled])
			}
			destL := int(s.outputX) + int(left)
			destT := int(s.outputY) + int(top)
			g.updatesBuf = append(g.updatesBuf, BitmapUpdate{
				DestLeft: destL, DestTop: destT,
				DestRight: destL + w - 1, DestBottom: destT + h - 1,
				Width: w, Height: h, Bpp: 4, Data: fillData,
			})
		}
	}
	if len(g.updatesBuf) > 0 {
		g.emitAndReleaseUpdates(g.updatesBuf)
	}
}

// onSurfaceToSurface handles RDPGFX_SURFACE_TO_SURFACE_PDU (MS-RDPEGFX 2.2.2.5).
// It copies a single source rectangle (rcSrc) from srcSurface to multiple destination points (destPts).
func (g *GfxHandler) onSurfaceToSurface(data []byte) {
	// Header: srcSurfaceId(2) + destSurfaceId(2) + rcSrc(8) + destPtsCount(2) = 14 bytes
	if len(data) < 14 {
		return
	}
	srcId := binary.LittleEndian.Uint16(data[0:])
	dstId := binary.LittleEndian.Uint16(data[2:])
	left := int(binary.LittleEndian.Uint16(data[4:]))
	top := int(binary.LittleEndian.Uint16(data[6:]))
	right := int(binary.LittleEndian.Uint16(data[8:]))
	bottom := int(binary.LittleEndian.Uint16(data[10:]))
	destPtsCount := int(binary.LittleEndian.Uint16(data[12:]))

	src, srcOk := g.surfaces[srcId]
	dst, dstOk := g.surfaces[dstId]
	if !srcOk || !dstOk {
		return
	}

	w := right - left
	h := bottom - top
	if w <= 0 || h <= 0 {
		return
	}

	srcStride := int(src.width) * 4
	dstStride := int(dst.width) * 4
	rowBytes := w * 4

	// Read source rect into temporary buffer
	srcBuf := make([]byte, w*h*4)
	for row := 0; row < h; row++ {
		srcRow := top + row
		if srcRow < 0 || srcRow >= int(src.height) {
			continue
		}
		srcOff := srcRow*srcStride + left*4
		dstOff := row * rowBytes
		if srcOff >= 0 && srcOff+rowBytes <= len(src.data) {
			copy(srcBuf[dstOff:dstOff+rowBytes], src.data[srcOff:srcOff+rowBytes])
		}
	}

	g.updatesBuf = g.updatesBuf[:0]
	offset := 14

	for i := 0; i < destPtsCount; i++ {
		if offset+4 > len(data) {
			break
		}
		destX := int(binary.LittleEndian.Uint16(data[offset:]))
		destY := int(binary.LittleEndian.Uint16(data[offset+2:]))
		offset += 4

		// Copy srcBuf to dst.data at (destX, destY)
		for row := 0; row < h; row++ {
			dstRow := destY + row
			if dstRow < 0 || dstRow >= int(dst.height) {
				continue
			}
			srcOff := row * rowBytes
			dstOff := dstRow*dstStride + destX*4
			if dstOff >= 0 && dstOff+rowBytes <= len(dst.data) {
				copy(dst.data[dstOff:dstOff+rowBytes], srcBuf[srcOff:srcOff+rowBytes])
			}
		}

		if dst.mapped && g.onBitmap != nil {
			needed := w * h * 4
			region := acquireBitmapBuf(needed)
			copy(region, srcBuf)
			destL := int(dst.outputX) + destX
			destT := int(dst.outputY) + destY
			g.updatesBuf = append(g.updatesBuf, BitmapUpdate{
				DestLeft: destL, DestTop: destT,
				DestRight: destL + w - 1, DestBottom: destT + h - 1,
				Width: w, Height: h, Bpp: 4, Data: region,
			})
		}
	}
	if len(g.updatesBuf) > 0 {
		g.emitAndReleaseUpdates(g.updatesBuf)
	}
}

// onSurfaceToCache handles RDPGFX_SURFACE_TO_CACHE_PDU (MS-RDPEGFX 2.2.2.6).
func (g *GfxHandler) onSurfaceToCache(data []byte) {
	if len(data) < 20 {
		return
	}
	surfId := binary.LittleEndian.Uint16(data[0:])
	// cacheKey := binary.LittleEndian.Uint64(data[2:10])
	cacheSlot := binary.LittleEndian.Uint16(data[10:])
	left := int(binary.LittleEndian.Uint16(data[12:]))
	top := int(binary.LittleEndian.Uint16(data[14:]))
	right := int(binary.LittleEndian.Uint16(data[16:]))
	bottom := int(binary.LittleEndian.Uint16(data[18:]))

	s, ok := g.surfaces[surfId]
	if !ok {
		return
	}
	w := right - left
	h := bottom - top
	if w <= 0 || h <= 0 {
		return
	}

	stride := int(s.width) * 4
	buf := make([]byte, w*h*4)
	for row := 0; row < h; row++ {
		sy := top + row
		if sy < 0 || sy >= int(s.height) {
			continue
		}
		srcOff := sy*stride + left*4
		dstOff := row * w * 4
		n := w * 4
		if srcOff >= 0 && srcOff+n <= len(s.data) {
			copy(buf[dstOff:dstOff+n], s.data[srcOff:srcOff+n])
		}
	}
	g.cacheEntries[cacheSlot] = cacheEntry{
		data:   buf,
		width:  w,
		height: h,
	}
}

func (g *GfxHandler) onCacheToSurface(data []byte) {
	if len(data) < 6 {
		return
	}
	cacheSlot := binary.LittleEndian.Uint16(data[0:])
	surfId := binary.LittleEndian.Uint16(data[2:])
	destCount := binary.LittleEndian.Uint16(data[4:])

	ce, hasCE := g.cacheEntries[cacheSlot]
	s, hasSurf := g.surfaces[surfId]
	if !hasCE || !hasSurf {
		return
	}

	g.updatesBuf = g.updatesBuf[:0]
	offset := 6
	for i := 0; i < int(destCount); i++ {
		if offset+4 > len(data) {
			break
		}
		dx := int(binary.LittleEndian.Uint16(data[offset:]))
		dy := int(binary.LittleEndian.Uint16(data[offset+2:]))
		offset += 4

		blitToSurface(s, dx, dy, ce.width, ce.height, ce.data)

		if s.mapped && g.onBitmap != nil {
			needed := ce.width * ce.height * 4
			region := acquireBitmapBuf(needed)
			copy(region, ce.data)
			destL := int(s.outputX) + dx
			destT := int(s.outputY) + dy
			g.updatesBuf = append(g.updatesBuf, BitmapUpdate{
				DestLeft: destL, DestTop: destT,
				DestRight: destL + ce.width - 1, DestBottom: destT + ce.height - 1,
				Width: ce.width, Height: ce.height, Bpp: 4, Data: region,
			})
		}
	}
	if len(g.updatesBuf) > 0 {
		g.emitAndReleaseUpdates(g.updatesBuf)
	}
}

func (g *GfxHandler) onEvictCacheEntry(data []byte) {
	if len(data) < 2 {
		return
	}
	slot := binary.LittleEndian.Uint16(data)
	delete(g.cacheEntries, slot)
}

func (g *GfxHandler) onCacheImportOffer() {
	var p [2]byte // importedEntriesCount = 0 (little-endian zero)
	g.sendPdu(cmdidCacheImportReply, p[:])
}

// --- Helpers ---

// emitCaVideoRects copies decoded RemoteFX tile regions from the surface
// pixel buffer into individual BitmapUpdate slices and emits them.
// Used by both onWireToSurface1Decode and onWireToSurface2Decode.
func (g *GfxHandler) emitCaVideoRects(s *surface, rects []rfxRect) {
	if !s.mapped || g.onBitmap == nil || len(rects) == 0 {
		return
	}
	g.updatesBuf = g.updatesBuf[:0]
	stride := int(s.width) * 4
	for _, rc := range rects {
		needed := rc.w * rc.h * 4
		region := acquireBitmapBuf(needed)
		rowBytes := rc.w * 4
		for row := 0; row < rc.h; row++ {
			srcOff := (rc.y+row)*stride + rc.x*4
			dstOff := row * rowBytes
			if srcOff+rowBytes <= len(s.data) {
				copy(region[dstOff:dstOff+rowBytes], s.data[srcOff:srcOff+rowBytes])
			}
		}
		destL := int(s.outputX) + rc.x
		destT := int(s.outputY) + rc.y
		g.updatesBuf = append(g.updatesBuf, BitmapUpdate{
			DestLeft: destL, DestTop: destT,
			DestRight: destL + rc.w - 1, DestBottom: destT + rc.h - 1,
			Width: rc.w, Height: rc.h, Bpp: 4, Data: region,
		})
	}
	g.emitAndReleaseUpdates(g.updatesBuf)
}

func blitToSurface(s *surface, x, y, w, h int, src []byte) {
	stride := int(s.width) * 4
	// Full-width fast path: when x==0 and w==surface.width the entire region
	// is contiguous in both src and s.data - replace h row-copies with one.
	if x == 0 && w == int(s.width) && y >= 0 && y+h <= int(s.height) {
		dstOff := y * stride
		n := h * stride
		if n <= len(src) && dstOff+n <= len(s.data) {
			copy(s.data[dstOff:dstOff+n], src[:n])
			return
		}
	}
	for row := range h {
		dy := y + row
		if dy < 0 || dy >= int(s.height) {
			continue
		}
		srcOff := row * w * 4
		dstOff := dy*stride + x*4
		n := w * 4
		if dstOff >= 0 && dstOff+n <= len(s.data) && srcOff+n <= len(src) {
			copy(s.data[dstOff:dstOff+n], src[srcOff:srcOff+n])
		}
	}
}

// emitBitmapPooled is like emitBitmap but releases `decoded` back to
// bitmapBufPool after the synchronous onBitmap callback returns.  Use this
// for codec output buffers that the GfxHandler owns end-to-end (currently
// uncompressed and planar).
func (g *GfxHandler) emitBitmapPooled(s *surface, x, y, w, h int, decoded []byte) {
	if !s.mapped || g.onBitmap == nil {
		releaseBitmapBuf(decoded)
		return
	}
	destL := int(s.outputX) + x
	destT := int(s.outputY) + y
	g.singleUpdate[0] = BitmapUpdate{
		DestLeft: destL, DestTop: destT,
		DestRight: destL + w - 1, DestBottom: destT + h - 1,
		Width: w, Height: h, Bpp: 4, Data: decoded,
	}
	g.emitAndReleaseUpdates(g.singleUpdate[:])
}

func (g *GfxHandler) emitBitmap(s *surface, x, y, w, h int, decoded []byte) {
	if !s.mapped || g.onBitmap == nil {
		return
	}
	destL := int(s.outputX) + x
	destT := int(s.outputY) + y
	g.singleUpdate[0] = BitmapUpdate{
		DestLeft: destL, DestTop: destT,
		DestRight: destL + w - 1, DestBottom: destT + h - 1,
		Width: w, Height: h, Bpp: 4, Data: decoded,
	}
	g.onBitmap(g.singleUpdate[:])
	g.singleUpdate[0].Data = nil // release reference; decoded is not pooled
}

// --- Codec: Uncompressed ---

func decodeUncompressed(data []byte, w, h int, pixFmt uint8) []byte {
	out := acquireBitmapBuf(w * h * 4)
	n := w * h * 4
	if len(data) >= n {
		copy(out, data[:n])
	} else {
		copy(out[:len(data)], data)
		// Zero the unfilled tail in case the slice was reused from the pool.
		clear(out[len(data):n])
	}
	return out
}

// --- Codec: Planar (RDP 6.0 Bitmap Codec, MS-RDPEGDI 2.2.2.5) ---

const (
	planarHeaderCLLMask = 0x07
	planarHeaderCS      = 0x08
	planarHeaderRLE     = 0x10
	planarHeaderNA      = 0x20
)

func decodePlanar(data []byte, w, h int) []byte {
	if len(data) < 1 || w <= 0 || h <= 0 {
		return acquireBitmapBuf(w * h * 4)
	}
	header := data[0]
	cll := header & planarHeaderCLLMask
	cs := (header & planarHeaderCS) != 0
	rle := (header & planarHeaderRLE) != 0
	noAlpha := (header & planarHeaderNA) != 0
	planeSize := w * h
	subW := (w + 1) / 2
	subH := (h + 1) / 2
	subSize := subW * subH
	offset := 1

	var alphaPlane, redPlane, greenPlane, bluePlane []byte
	defer func() {
		releasePlaneBuf(alphaPlane)
		releasePlaneBuf(redPlane)
		releasePlaneBuf(greenPlane)
		releasePlaneBuf(bluePlane)
	}()
	if !rle {
		if !noAlpha {
			alphaPlane, offset = readRawPlane(data, offset, planeSize)
		}
		redPlane, offset = readRawPlane(data, offset, planeSize)
		if cs {
			greenPlane, offset = readRawPlane(data, offset, subSize)
			bluePlane, offset = readRawPlane(data, offset, subSize)
		} else {
			greenPlane, offset = readRawPlane(data, offset, planeSize)
			bluePlane, offset = readRawPlane(data, offset, planeSize)
		}
	} else {
		if !noAlpha {
			alphaPlane, offset = decodePlaneRLE(data, offset, w, h)
		}
		redPlane, offset = decodePlaneRLE(data, offset, w, h)
		if cs {
			greenPlane, offset = decodePlaneRLE(data, offset, subW, subH)
			bluePlane, offset = decodePlaneRLE(data, offset, subW, subH)
		} else {
			greenPlane, offset = decodePlaneRLE(data, offset, w, h)
			bluePlane, offset = decodePlaneRLE(data, offset, w, h)
		}
	}
	_ = offset

	out := acquireBitmapBuf(planeSize * 4)
	if cll == 0 {
		// Standard RGB
		rp := planeOrZero(redPlane, planeSize)
		gp := planeOrZero(greenPlane, planeSize)
		bp := planeOrZero(bluePlane, planeSize)
		ap := alphaPlane
		hasAlpha := !noAlpha && ap != nil && len(ap) >= planeSize
		if hasAlpha {
			ap = ap[:planeSize]
			for i := range planeSize {
				j := i * 4
				out[j] = bp[i]
				out[j+1] = gp[i]
				out[j+2] = rp[i]
				out[j+3] = ap[i]
			}
		} else {
			for i := range planeSize {
				j := i * 4
				out[j] = bp[i]
				out[j+1] = gp[i]
				out[j+2] = rp[i]
				out[j+3] = 0xFF
			}
		}
	} else {
		// YCoCg
		yp := planeOrZero(redPlane, planeSize)
		gp := planeOrZero(greenPlane, subSize)
		bp := planeOrZero(bluePlane, subSize)
		ap := alphaPlane
		hasAlpha := !noAlpha && ap != nil && len(ap) >= planeSize
		cllShift := cll - 1
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				i := y*w + x
				var coVal, cgVal byte
				if cs {
					coVal = gp[(y/2)*subW+(x/2)]
					cgVal = bp[(y/2)*subW+(x/2)]
				} else {
					coVal = gp[i]
					cgVal = bp[i]
				}
				yVal := int(yp[i])
				co := int(int8(coVal)) << cllShift
				cg := int(int8(cgVal)) << cllShift
				r := clampByte(yVal + co - cg)
				g := clampByte(yVal + cg)
				b := clampByte(yVal - co - cg)
				a := byte(0xFF)
				if hasAlpha {
					a = ap[i]
				}
				j := i * 4
				out[j] = b
				out[j+1] = g
				out[j+2] = r
				out[j+3] = a
			}
		}
	}
	return out
}

// planeOrZero returns a slice of exactly `size` bytes, either the input
// plane (truncated if longer) or a zero-filled buffer when the plane is
// nil or short.  Used to drop per-pixel nil/bounds checks in decodePlanar.
func planeOrZero(plane []byte, size int) []byte {
	if len(plane) >= size {
		return plane[:size]
	}
	out := make([]byte, size)
	copy(out, plane)
	return out
}

func readRawPlane(data []byte, offset, size int) ([]byte, int) {
	plane := acquirePlaneBuf(size)
	end := min(offset+size, len(data))
	if offset < end {
		copy(plane, data[offset:end])
		if end-offset < size {
			clear(plane[end-offset:])
		}
	} else {
		clear(plane)
	}
	return plane, offset + size
}

// decodePlaneRLE decodes one plane using RDP 6.0 RLE decompression (MS-RDPEGDI 2.2.2.5.1.2).
func decodePlaneRLE(data []byte, offset, w, h int) ([]byte, int) {
	planeSize := w * h
	out := acquirePlaneBuf(planeSize)
	if offset >= len(data) || planeSize == 0 {
		clear(out)
		return out, offset
	}

	for y := 0; y < h; y++ {
		dstRow := out[y*w : (y+1)*w]
		var prevRow []byte
		if y > 0 {
			prevRow = out[(y-1)*w : y*w]
		}

		x := 0
		var pixel int16

		for x < w && offset < len(data) {
			ctrl := data[offset]
			offset++

			runLen := int(ctrl & 0x0F)
			rawBytes := int((ctrl >> 4) & 0x0F)

			if runLen == 1 {
				runLen = rawBytes + 16
				rawBytes = 0
			} else if runLen == 2 {
				runLen = rawBytes + 32
				rawBytes = 0
			}

			if prevRow == nil {
				// Scanline 0: absolute values
				for rawBytes > 0 && x < w && offset < len(data) {
					pixel = int16(data[offset])
					offset++
					dstRow[x] = byte(pixel)
					x++
					rawBytes--
				}
				for runLen > 0 && x < w {
					dstRow[x] = byte(pixel)
					x++
					runLen--
				}
			} else {
				// Scanline > 0: delta values relative to previous scanline
				for rawBytes > 0 && x < w && offset < len(data) {
					deltaValue := int16(data[offset])
					offset++
					if deltaValue&1 != 0 {
						pixel = -((deltaValue >> 1) + 1)
					} else {
						pixel = deltaValue >> 1
					}
					dstRow[x] = byte(int16(prevRow[x]) + pixel)
					x++
					rawBytes--
				}
				for runLen > 0 && x < w {
					dstRow[x] = byte(int16(prevRow[x]) + pixel)
					x++
					runLen--
				}
			}
		}
	}
	return out, offset
}

// --- Codec: ClearCodec (MS-RDPEGFX 2.2.4) ---

var clearLog2Floor = [256]int{
	0, 0, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 3, 3, 3, 3, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
	7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7,
}

func (ctx *clearCodecCtx) decode(data []byte, w, h int) []byte {
	if len(data) < 2 {
		return make([]byte, w*h*4)
	}
	flags := data[0]
	// seqNumber := data[1]
	off := 2

	if flags&0x04 != 0 { // CLEARCODEC_FLAG_CACHE_RESET
		ctx.resetVBar()
	}

	out := make([]byte, w*h*4)
	var glyphIndex uint16
	hasGlyphIndex := false

	if flags&(0x01|0x02) != 0 { // CLEARCODEC_FLAG_GLYPH_INDEX | CLEARCODEC_FLAG_GLYPH_HIT
		if off+2 <= len(data) {
			glyphIndex = binary.LittleEndian.Uint16(data[off:])
			hasGlyphIndex = true
			off += 2
		}
	}

	if flags&0x02 != 0 { // CLEARCODEC_FLAG_GLYPH_HIT
		if hasGlyphIndex {
			if cached, ok := ctx.glyphStorage[glyphIndex]; ok && len(cached) == w*h*4 {
				copy(out, cached)
			}
		}
		return out
	}

	if off+12 > len(data) {
		return out
	}

	residualLen := int(binary.LittleEndian.Uint32(data[off:]))
	bandsLen := int(binary.LittleEndian.Uint32(data[off+4:]))
	subcodecLen := int(binary.LittleEndian.Uint32(data[off+8:]))
	off += 12

	if residualLen > 0 && off+residualLen <= len(data) {
		decodeResidual(data[off:off+residualLen], w, h, out)
	}
	off += residualLen
	if bandsLen > 0 && off >= 0 && off+bandsLen <= len(data) {
		ctx.decodeBands(data[off:off+bandsLen], w, h, out)
	}
	off += bandsLen
	if subcodecLen > 0 && off >= 0 && off+subcodecLen <= len(data) {
		ctx.decodeSubcodec(data[off:off+subcodecLen], w, h, out)
	}

	if (flags&0x01 != 0) && hasGlyphIndex {
		cached := make([]byte, len(out))
		copy(cached, out)
		ctx.glyphStorage[glyphIndex] = cached
	}

	return out
}

func decodeResidual(data []byte, w, h int, out []byte) {
	totalPixels := w * h
	pixelIndex := 0
	off := 0
	for off+4 <= len(data) && pixelIndex < totalPixels {
		b := data[off]
		g := data[off+1]
		r := data[off+2]
		runLen := int(data[off+3])
		off += 4
		if runLen >= 0xFF {
			if off+2 > len(data) {
				break
			}
			runLen = int(binary.LittleEndian.Uint16(data[off:]))
			off += 2
			if runLen >= 0xFFFF {
				if off+4 > len(data) {
					break
				}
				runLen = int(binary.LittleEndian.Uint32(data[off:]))
				off += 4
			}
		}
		pixelU32 := uint32(b) | uint32(g)<<8 | uint32(r)<<16 | uint32(0xFF)<<24
		end := min(pixelIndex+runLen, totalPixels)
		for i := pixelIndex; i < end; i++ {
			binary.LittleEndian.PutUint32(out[i*4:], pixelU32)
		}
		pixelIndex = end
	}
}

func (ctx *clearCodecCtx) decodeBands(data []byte, surfW, surfH int, out []byte) {
	off := 0
	for off+11 <= len(data) {
		xStart := int(binary.LittleEndian.Uint16(data[off:]))
		xEnd := int(binary.LittleEndian.Uint16(data[off+2:]))
		yStart := int(binary.LittleEndian.Uint16(data[off+4:]))
		yEnd := int(binary.LittleEndian.Uint16(data[off+6:]))
		blueBg := data[off+8]
		greenBg := data[off+9]
		redBg := data[off+10]
		off += 11

		if xEnd < xStart || yEnd < yStart {
			continue
		}
		bandHeight := yEnd - yStart + 1
		vBarCount := xEnd - xStart + 1
		colorBkg := uint32(blueBg) | uint32(greenBg)<<8 | uint32(redBg)<<16 | uint32(0xFF)<<24

		for i := 0; i < vBarCount; i++ {
			if off+2 > len(data) {
				return
			}
			vBarHeader := binary.LittleEndian.Uint16(data[off:])
			off += 2

			var curVBar vBarEntry
			var vBarShortEntry vBarEntry
			vBarUpdate := false
			var vBarYOn, vBarShortPixelCount int

			if (vBarHeader & 0xC000) == 0x4000 { // SHORT_VBAR_CACHE_HIT
				vBarIndex := int(vBarHeader & 0x3FFF)
				if vBarIndex < len(ctx.shortVBarStorage) {
					vBarShortEntry = ctx.shortVBarStorage[vBarIndex]
				}
				if off >= len(data) {
					return
				}
				vBarYOn = int(data[off])
				off++
				vBarShortPixelCount = len(vBarShortEntry.pixels)
				vBarUpdate = true
			} else if (vBarHeader & 0xC000) == 0x0000 { // SHORT_VBAR_CACHE_MISS
				vBarYOn = int(vBarHeader & 0xFF)
				vBarYOff := int((vBarHeader >> 8) & 0x3F)
				if vBarYOff >= vBarYOn {
					vBarShortPixelCount = vBarYOff - vBarYOn
				}
				if off+vBarShortPixelCount*3 > len(data) {
					return
				}
				shortPixels := make([]uint32, vBarShortPixelCount)
				for p := 0; p < vBarShortPixelCount; p++ {
					b := data[off]
					g := data[off+1]
					r := data[off+2]
					off += 3
					shortPixels[p] = uint32(b) | uint32(g)<<8 | uint32(r)<<16 | uint32(0xFF)<<24
				}
				vBarShortEntry = vBarEntry{pixels: shortPixels}
				if ctx.shortVBarCursor < len(ctx.shortVBarStorage) {
					ctx.shortVBarStorage[ctx.shortVBarCursor] = vBarShortEntry
				}
				ctx.shortVBarCursor = (ctx.shortVBarCursor + 1) % len(ctx.shortVBarStorage)
				vBarUpdate = true
			} else if (vBarHeader & 0x8000) == 0x8000 { // VBAR_CACHE_HIT
				vBarIndex := int(vBarHeader & 0x7FFF)
				if vBarIndex < len(ctx.vBarStorage) {
					curVBar = ctx.vBarStorage[vBarIndex]
				}
				if len(curVBar.pixels) == 0 {
					vBarPixels := make([]uint32, bandHeight)
					for y := 0; y < bandHeight; y++ {
						vBarPixels[y] = colorBkg
					}
					curVBar = vBarEntry{pixels: vBarPixels}
				}
			} else {
				return
			}

			if vBarUpdate {
				vBarPixels := make([]uint32, bandHeight)
				for y := 0; y < bandHeight; y++ {
					if y < vBarYOn || y >= vBarYOn+vBarShortPixelCount {
						vBarPixels[y] = colorBkg
					} else {
						vBarPixels[y] = vBarShortEntry.pixels[y-vBarYOn]
					}
				}
				curVBar = vBarEntry{pixels: vBarPixels}
				if ctx.vBarCursor < len(ctx.vBarStorage) {
					ctx.vBarStorage[ctx.vBarCursor] = curVBar
				}
				ctx.vBarCursor = (ctx.vBarCursor + 1) % len(ctx.vBarStorage)
			}

			// Render column x = xStart + i
			dstX := xStart + i
			if dstX >= 0 && dstX < surfW {
				for y := 0; y < len(curVBar.pixels); y++ {
					dstY := yStart + y
					if dstY >= 0 && dstY < surfH {
						dstIdx := (dstY*surfW + dstX) * 4
						if dstIdx+4 <= len(out) {
							binary.LittleEndian.PutUint32(out[dstIdx:], curVBar.pixels[y])
						}
					}
				}
			}
		}
	}
}

func (ctx *clearCodecCtx) decodeSubcodec(data []byte, surfW, surfH int, out []byte) {
	off := 0
	for off+13 <= len(data) {
		xStart := int(binary.LittleEndian.Uint16(data[off:]))
		yStart := int(binary.LittleEndian.Uint16(data[off+2:]))
		width := int(binary.LittleEndian.Uint16(data[off+4:]))
		height := int(binary.LittleEndian.Uint16(data[off+6:]))
		bmpLen := int(binary.LittleEndian.Uint32(data[off+8:]))
		subcodecId := data[off+12]
		off += 13
		if off+bmpLen > len(data) {
			break
		}
		bmpData := data[off : off+bmpLen]
		off += bmpLen

		if subcodecId == 0 { // Uncompressed BGR24
			srcOff := 0
			for y := 0; y < height; y++ {
				dstY := yStart + y
				for x := 0; x < width; x++ {
					if srcOff+3 > len(bmpData) {
						break
					}
					b := bmpData[srcOff]
					g := bmpData[srcOff+1]
					r := bmpData[srcOff+2]
					srcOff += 3
					dstX := xStart + x
					if dstX >= 0 && dstX < surfW && dstY >= 0 && dstY < surfH {
						dstIdx := (dstY*surfW + dstX) * 4
						if dstIdx+4 <= len(out) {
							out[dstIdx] = b
							out[dstIdx+1] = g
							out[dstIdx+2] = r
							out[dstIdx+3] = 0xFF
						}
					}
				}
			}
		} else if subcodecId == 1 { // CLEARCODEC_SUBCODEC_NSCODEC
			decodeNSCodec(bmpData, width, height, out, xStart, yStart, surfW, surfH)
		} else if subcodecId == 2 { // CLEARCODEC_SUBCODEC_RLEX
			if len(bmpData) < 1 {
				continue
			}
			paletteCount := int(bmpData[0])
			if paletteCount < 1 || paletteCount > 127 || 1+paletteCount*3 > len(bmpData) {
				continue
			}
			palette := make([]uint32, paletteCount)
			pOff := 1
			for p := 0; p < paletteCount; p++ {
				b := bmpData[pOff]
				g := bmpData[pOff+1]
				r := bmpData[pOff+2]
				pOff += 3
				palette[p] = uint32(b) | uint32(g)<<8 | uint32(r)<<16 | uint32(0xFF)<<24
			}
			numBits := clearLog2Floor[paletteCount-1] + 1
			depthMask := (1 << (8 - numBits)) - 1
			stopMask := (1 << numBits) - 1

			pixelCount := width * height
			pixelIndex := 0
			x := 0
			y := 0

			for pOff < len(bmpData) && pixelIndex < pixelCount {
				if pOff+2 > len(bmpData) {
					break
				}
				tmp := int(bmpData[pOff])
				runLengthFactor := int(bmpData[pOff+1])
				pOff += 2

				suiteDepth := (tmp >> numBits) & depthMask
				stopIndex := tmp & stopMask
				startIndex := stopIndex - suiteDepth

				if runLengthFactor >= 0xFF {
					if pOff+2 > len(bmpData) {
						break
					}
					runLengthFactor = int(binary.LittleEndian.Uint16(bmpData[pOff:]))
					pOff += 2
					if runLengthFactor >= 0xFFFF {
						if pOff+4 > len(bmpData) {
							break
						}
						runLengthFactor = int(binary.LittleEndian.Uint32(bmpData[pOff:]))
						pOff += 4
					}
				}

				if startIndex < 0 || startIndex >= paletteCount || stopIndex >= paletteCount {
					break
				}

				color := palette[startIndex]
				for r := 0; r < runLengthFactor && pixelIndex < pixelCount; r++ {
					dstX := xStart + x
					dstY := yStart + y
					if dstX >= 0 && dstX < surfW && dstY >= 0 && dstY < surfH {
						dstIdx := (dstY*surfW + dstX) * 4
						if dstIdx+4 <= len(out) {
							binary.LittleEndian.PutUint32(out[dstIdx:], color)
						}
					}
					x++
					if x >= width {
						x = 0
						y++
					}
					pixelIndex++
				}

				for s := 0; s <= suiteDepth && pixelIndex < pixelCount; s++ {
					idx := startIndex + s
					if idx < paletteCount {
						ccolor := palette[idx]
						dstX := xStart + x
						dstY := yStart + y
						if dstX >= 0 && dstX < surfW && dstY >= 0 && dstY < surfH {
							dstIdx := (dstY*surfW + dstX) * 4
							if dstIdx+4 <= len(out) {
								binary.LittleEndian.PutUint32(out[dstIdx:], ccolor)
							}
						}
					}
					x++
					if x >= width {
						x = 0
						y++
					}
					pixelIndex++
				}
			}
		}
	}
}

// clampByte clamps an integer to [0, 255].
func clampByte(v int) byte {
	return byte(max(0, min(255, v)))
}
