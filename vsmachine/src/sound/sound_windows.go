package sound

import (
	"context"
	"encoding/binary"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"net"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"golang.org/x/sys/windows"
)

// On Windows the sound is WASAPI's loopback: what the default output plays,
// read back as it is mixed, then mixed to one channel at SoundRate. The
// computer's Device runs as a service in a session with no sound of its own,
// so the helper in the session being drawn captures it, and the service reads
// it from there (desktop).
func OpenLocal(role.Role) (Source, error) { return newLoopback() }

// AnswerSound is the helper's side of the sound link: open, read what has
// been captured since the last read, close.
func AnswerSound(conn net.Conn) {
	var held *loopback
	defer func() {
		if held != nil {
			held.Close()
		}
	}()
	bridge.Serve(conn, func(kind byte, _ []byte) ([]byte, error) {
		switch kind {
		case bridge.AskSoundOpen:
			if held == nil {
				var err error
				if held, err = newLoopback(); err != nil {
					return nil, err
				}
			}
		case bridge.AskSoundRead:
			if held == nil {
				return nil, ErrSoundClosed
			}
			samples, err := held.take()
			if err != nil {
				return nil, err
			}
			return bytesOf(samples), nil
		case bridge.AskSoundClose:
			if held != nil {
				held.Close()
				held = nil
			}
		}
		return nil, nil
	})
}

func bytesOf(samples []int16) []byte {
	out := make([]byte, len(samples)*2)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(out[i*2:], uint16(s))
	}
	return out
}

// ---- WASAPI loopback ----

var (
	soundOle32              = windows.NewLazySystemDLL("ole32.dll")
	procSoundCoInitializeEx = soundOle32.NewProc("CoInitializeEx")
	procSoundCoUninitialize = soundOle32.NewProc("CoUninitialize")
	procSoundCoCreate       = soundOle32.NewProc("CoCreateInstance")
	procSoundCoTaskMemFree  = soundOle32.NewProc("CoTaskMemFree")

	clsidDeviceEnumerator = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidDeviceEnumerator   = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidAudioClient        = windows.GUID{Data1: 0x1CB9AD4C, Data2: 0xDBFA, Data3: 0x4C32, Data4: [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidAudioCaptureClient = windows.GUID{Data1: 0xC8ADBD64, Data2: 0xE71E, Data3: 0x48A0, Data4: [8]byte{0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}}
	subtypeFloat          = windows.GUID{Data1: 0x00000003, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
	subtypePCM            = windows.GUID{Data1: 0x00000001, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
)

// The vtable slots used, counted from IUnknown's three.
const (
	slotRelease          = 2
	slotDefaultEndpoint  = 4  // IMMDeviceEnumerator.GetDefaultAudioEndpoint
	slotActivate         = 3  // IMMDevice.Activate
	slotInitialize       = 3  // IAudioClient.Initialize
	slotMixFormat        = 8  // IAudioClient.GetMixFormat
	slotStart            = 10 // IAudioClient.Start
	slotStop             = 11 // IAudioClient.Stop
	slotService          = 14 // IAudioClient.GetService
	slotGetBuffer        = 3  // IAudioCaptureClient.GetBuffer
	slotReleaseBuffer    = 4  // IAudioCaptureClient.ReleaseBuffer
	slotNextPacketSize   = 5  // IAudioCaptureClient.GetNextPacketSize
	clsctxAll            = 0x17
	streamFlagsLoopback  = 0x00020000
	bufferFlagsSilent    = 0x2
	waveFormatPCM        = 1
	waveFormatFloat      = 3
	waveFormatExtensible = 0xFFFE
)

// waveFormat is WAVEFORMATEXTENSIBLE; the fields past CbSize are read only
// when the tag says they are there.
type waveFormat struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	CbSize         uint16
	ValidBits      uint16
	ChannelMask    uint32
	SubFormat      windows.GUID
}

// comCall is method slot of the COM object at obj.
func comCall(obj uintptr, slot int, args ...uintptr) int32 {
	vtable := *(*uintptr)(unsafe.Pointer(obj))
	method := *(*uintptr)(unsafe.Pointer(vtable + uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(method, append([]uintptr{obj}, args...)...)
	return int32(r)
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, slotRelease)
	}
}

// How much captured sound is kept between reads: a second.
const loopbackKeep = SoundRate

// loopback captures what the default output plays, on a thread of its own.
type loopback struct {
	mu   sync.Mutex
	buf  []int16
	err  error
	wake chan struct{}
	quit chan struct{}
	done chan struct{}
	once sync.Once
}

func newLoopback() (*loopback, error) {
	l := &loopback{wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
	ready := make(chan error, 1)
	go l.run(ready)
	if err := <-ready; err != nil {
		<-l.done
		return nil, err
	}
	return l, nil
}

func (l *loopback) run(ready chan<- error) {
	// COM objects belong to the thread that made them.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(l.done)
	procSoundCoInitializeEx.Call(0, 0)
	defer procSoundCoUninitialize.Call()

	var enumerator, device, client, capture uintptr
	defer func() {
		comRelease(capture)
		comRelease(client)
		comRelease(device)
		comRelease(enumerator)
	}()
	if hr, _, _ := procSoundCoCreate.Call(uintptr(unsafe.Pointer(&clsidDeviceEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidDeviceEnumerator)), uintptr(unsafe.Pointer(&enumerator))); int32(hr) < 0 {
		ready <- wire.ErrNoSound
		return
	}
	// eRender, eConsole: the output the computer plays its sound on.
	if comCall(enumerator, slotDefaultEndpoint, 0, 0, uintptr(unsafe.Pointer(&device))) < 0 {
		ready <- wire.ErrNoSound
		return
	}
	if comCall(device, slotActivate, uintptr(unsafe.Pointer(&iidAudioClient)), clsctxAll, 0, uintptr(unsafe.Pointer(&client))) < 0 {
		ready <- wire.ErrNoSound
		return
	}
	var format *waveFormat
	if comCall(client, slotMixFormat, uintptr(unsafe.Pointer(&format))) < 0 || format == nil {
		ready <- wire.ErrNoSound
		return
	}
	defer procSoundCoTaskMemFree.Call(uintptr(unsafe.Pointer(format)))
	kind := sampleKind(format)
	if kind == 0 {
		ready <- errSoundFormat
		return
	}
	// Shared, as loopback, with 200 ms of buffer in 100 ns units.
	if comCall(client, slotInitialize, 0, streamFlagsLoopback, 2000000, 0, uintptr(unsafe.Pointer(format)), 0) < 0 {
		ready <- errSoundUnreadable
		return
	}
	if comCall(client, slotService, uintptr(unsafe.Pointer(&iidAudioCaptureClient)), uintptr(unsafe.Pointer(&capture))) < 0 {
		ready <- errSoundUnreadable
		return
	}
	if comCall(client, slotStart) < 0 {
		ready <- errSoundUnreadable
		return
	}
	defer comCall(client, slotStop)
	ready <- nil

	mix := newResampler(int(format.SamplesPerSec), int(format.Channels), kind)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-l.quit:
			return
		case <-tick.C:
		}
		for {
			var packet uint32
			if comCall(capture, slotNextPacketSize, uintptr(unsafe.Pointer(&packet))) < 0 {
				l.fail(ErrSoundClosed)
				return
			}
			if packet == 0 {
				break
			}
			var data uintptr
			var frames, flags uint32
			if comCall(capture, slotGetBuffer, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)),
				uintptr(unsafe.Pointer(&flags)), 0, 0) < 0 {
				l.fail(ErrSoundClosed)
				return
			}
			samples := mix.convert(data, int(frames), flags&bufferFlagsSilent != 0)
			comCall(capture, slotReleaseBuffer, uintptr(frames))
			l.push(samples)
		}
	}
}

// sampleKind is how one sample is stored: 'f' a 32-bit float, 's' a 16-bit
// integer, 'l' a 32-bit integer, or 0 for anything else.
func sampleKind(f *waveFormat) byte {
	tag := f.FormatTag
	if tag == waveFormatExtensible {
		switch f.SubFormat {
		case subtypeFloat:
			tag = waveFormatFloat
		case subtypePCM:
			tag = waveFormatPCM
		}
	}
	switch {
	case tag == waveFormatFloat && f.BitsPerSample == 32:
		return 'f'
	case tag == waveFormatPCM && f.BitsPerSample == 16:
		return 's'
	case tag == waveFormatPCM && f.BitsPerSample == 32:
		return 'l'
	}
	return 0
}

func (l *loopback) push(samples []int16) {
	if len(samples) == 0 {
		return
	}
	l.mu.Lock()
	l.buf = append(l.buf, samples...)
	if len(l.buf) > loopbackKeep {
		l.buf = l.buf[len(l.buf)-loopbackKeep:]
	}
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *loopback) fail(err error) {
	l.mu.Lock()
	l.err = err
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// take hands over what has been captured since it was last called.
func (l *loopback) take() ([]int16, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.buf
	l.buf = nil
	if len(out) == 0 && l.err != nil {
		return nil, l.err
	}
	return out, nil
}

func (l *loopback) Read(ctx context.Context) ([]int16, error) {
	for {
		if samples, err := l.take(); err != nil || len(samples) > 0 {
			return samples, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-l.wake:
		}
	}
}

func (l *loopback) Close() {
	l.once.Do(func() { close(l.quit) })
	<-l.done
}

// ---- to one channel at SoundRate ----

// resampler mixes every channel to one and resamples it to SoundRate, carrying
// where it is from one buffer to the next.
type resampler struct {
	channels int
	kind     byte
	step     float64
	pos      float64
	last     float64
}

func newResampler(rate, channels int, kind byte) *resampler {
	return &resampler{channels: max(channels, 1), kind: kind, step: float64(rate) / SoundRate}
}

func (r *resampler) convert(data uintptr, frames int, silent bool) []int16 {
	if frames <= 0 {
		return nil
	}
	mono := make([]float64, frames)
	if !silent && data != 0 {
		n := frames * r.channels
		switch r.kind {
		case 'f':
			raw := unsafe.Slice((*float32)(unsafe.Pointer(data)), n)
			for i := range mono {
				sum := 0.0
				for c := 0; c < r.channels; c++ {
					sum += float64(raw[i*r.channels+c])
				}
				mono[i] = sum / float64(r.channels) * 32767
			}
		case 's':
			raw := unsafe.Slice((*int16)(unsafe.Pointer(data)), n)
			for i := range mono {
				sum := 0.0
				for c := 0; c < r.channels; c++ {
					sum += float64(raw[i*r.channels+c])
				}
				mono[i] = sum / float64(r.channels)
			}
		case 'l':
			raw := unsafe.Slice((*int32)(unsafe.Pointer(data)), n)
			for i := range mono {
				sum := 0.0
				for c := 0; c < r.channels; c++ {
					sum += float64(raw[i*r.channels+c] >> 16)
				}
				mono[i] = sum / float64(r.channels)
			}
		}
	}
	// Positions run from -1, the last sample of the buffer before, to just
	// short of the last sample of this one; what is past that is the next
	// buffer's.
	at := func(i int) float64 {
		if i < 0 {
			return r.last
		}
		return mono[i]
	}
	out := make([]int16, 0, int(float64(frames)/r.step)+1)
	for r.pos < float64(frames-1) {
		i := int(r.pos)
		if r.pos < 0 {
			i = -1
		}
		v := at(i) + (at(i+1)-at(i))*(r.pos-float64(i))
		out = append(out, int16(max(-32768, min(32767, v))))
		r.pos += r.step
	}
	r.pos -= float64(frames)
	r.last = mono[frames-1]
	return out
}
