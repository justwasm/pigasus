package voice

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestMicwire_FrameRoundtrip(t *testing.T) {
	buf := new(bytes.Buffer)
	payload := []byte("pcm-audio-sample-data-12345678")

	if err := WriteFrame(buf, FrameAudio, payload); err != nil {
		t.Fatalf("WriteFrame failed: %v", err)
	}

	ft, gotPayload, err := ReadFrame(buf)
	if err != nil {
		t.Fatalf("ReadFrame failed: %v", err)
	}
	if ft != FrameAudio {
		t.Fatalf("expected frameType == FrameAudio (0x01), got 0x%02x", ft)
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Fatalf("payload mismatch: got %q, want %q", gotPayload, payload)
	}
}

func TestMicwire_Handshake(t *testing.T) {
	rate, err := ParseSpeakerHello("JETSKI-AUDIO/1 speaker rate=24000\n")
	if err != nil {
		t.Fatalf("ParseSpeakerHello failed: %v", err)
	}
	if rate != 24000 {
		t.Fatalf("expected rate == 24000, got %d", rate)
	}

	// Test SpeakerHello roundtrip with mock pipe
	clientReader, serverWriter := io.Pipe()
	serverReader, clientWriter := io.Pipe()

	clientRW := struct {
		io.Reader
		io.Writer
	}{clientReader, clientWriter}

	serverDone := make(chan error, 1)
	go func() {
		line, err := ReadLine(serverReader)
		if err != nil {
			serverDone <- err
			return
		}
		r, err := ParseSpeakerHello(line)
		if err != nil || r != 24000 {
			serverDone <- err
			return
		}
		serverDone <- ReplyOK(serverWriter)
	}()

	if err := SpeakerHello(clientRW, 24000); err != nil {
		t.Fatalf("SpeakerHello client failed: %v", err)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("SpeakerHello server failed: %v", err)
	}
}

func TestMicwire_ServerClientRoundtrip(t *testing.T) {
	server, err := NewMicServer("127.0.0.1:0")
	if err != nil {
		t.Fatalf("NewMicServer failed: %v", err)
	}
	defer server.Close()
	server.newSpeaker = func(int, int) (LiveSpeaker, error) { return newAudioBuffer(), nil }
	server.newCapture = func(int, func([]byte)) (LiveMicrophone, error) {
		return &AudioCapture{disabled: true}, nil
	}

	go func() {
		_ = server.Serve()
	}()

	addr := server.Addr().String()
	receivedCh := make(chan []byte, 10)
	onAudio := func(chunk []byte) {
		receivedCh <- chunk
	}

	stream, err := DialRemoteAudio(addr, onAudio)
	if err != nil {
		t.Fatalf("DialRemoteAudio failed: %v", err)
	}
	defer stream.Close()

	player := NewRemoteAudioPlayer(stream)
	capture := NewRemoteAudioCapture(stream)

	if capture.IsMuted() {
		t.Fatal("expected unmuted initially")
	}
	capture.ToggleMute()
	if !capture.IsMuted() {
		t.Fatal("expected muted after toggle")
	}
	capture.ToggleMute()

	// Send speaker frame from client to server
	testPCM := make([]byte, 1024)
	n, err := player.Write(testPCM)
	if err != nil {
		t.Fatalf("player.Write failed: %v", err)
	}
	if n != len(testPCM) {
		t.Fatalf("player.Write wrote %d bytes, want %d", n, len(testPCM))
	}

	player.Clear()

	// Verify client wire stats
	stats := stream.WireStats()
	if stats.SentFrames < 1 {
		t.Errorf("expected at least 1 sent frame, got %d", stats.SentFrames)
	}
	if stats.SentBytes < 1024 {
		t.Errorf("expected at least 1024 sent bytes, got %d", stats.SentBytes)
	}
}

func TestMicwire_WireStats(t *testing.T) {
	stream := &RemoteAudioStream{}
	stats := stream.WireStats()
	if stats.SentFrames != 0 || stats.SentBytes != 0 || stats.RecvFrames != 0 || stats.RecvBytes != 0 {
		t.Fatalf("expected initial stats 0, got %+v", stats)
	}

	stream.sentFrames.Add(5)
	stream.sentBytes.Add(2048)
	stream.recvFrames.Add(10)
	stream.recvBytes.Add(4096)

	stats = stream.WireStats()
	if stats.SentFrames != 5 || stats.SentBytes != 2048 || stats.RecvFrames != 10 || stats.RecvBytes != 4096 {
		t.Fatalf("stats mismatch, got %+v", stats)
	}
}

// newTestMicConnection serves an injected audio endpoint over an in-memory connection.
func newTestMicConnection(t *testing.T, speaker LiveSpeaker, speakerErr error) (net.Conn, func()) {
	t.Helper()
	server := &MicServer{
		newSpeaker: func(int, int) (LiveSpeaker, error) { return speaker, speakerErr },
		newCapture: func(int, func([]byte)) (LiveMicrophone, error) {
			if speakerErr != nil {
				t.Error("microphone initialized after speaker failure")
			}
			return &AudioCapture{disabled: true}, nil
		},
	}
	client, peer := net.Pipe()
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.handleConn(peer)
	}()
	finish := func() {
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("server did not close the audio connection")
		}
	}
	t.Cleanup(finish)
	return client, finish
}

func TestMicwire_SpeakerFailureRejectsHandshake(t *testing.T) {
	wantErr := errors.New("speaker unavailable")
	client, _ := newTestMicConnection(t, nil, wantErr)
	if err := SpeakerHello(client, 24000); err == nil || !strings.Contains(err.Error(), wantErr.Error()) {
		t.Fatalf("handshake error = %v, want explicit speaker failure", err)
	}
}

func TestMicwire_OutputFailureClosesConnection(t *testing.T) {
	// A closed stream is a deterministic failing LiveSpeaker with no hardware.
	output := newAudioBuffer()
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	client, _ := newTestMicConnection(t, output, nil)
	if err := SpeakerHello(client, 24000); err != nil {
		t.Fatal(err)
	}
	if err := WriteFrame(client, FrameAudio, []byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := client.Read(b[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("read after failed output = %v, want closed connection", err)
	}
}

func TestMicwire_RemoteFlushReleasesShortAudio(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	stream := &RemoteAudioStream{conn: client}
	player := NewRemoteAudioPlayer(stream)
	done := make(chan error, 1)
	go func() {
		kind, payload, err := ReadFrame(peer)
		if err == nil && (kind != FrameControl || string(payload) != "flush") {
			err = errors.New("expected flush control frame")
		}
		done <- err
	}()
	player.Flush()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMicwire_ServerFlushReleasesShortAudio(t *testing.T) {
	output := newAudioBuffer()
	client, finish := newTestMicConnection(t, output, nil)
	if err := SpeakerHello(client, 24000); err != nil {
		t.Fatal(err)
	}
	pcm := []byte{0x42, 0x21, 0x43, 0x22}
	player := NewRemoteAudioPlayer(&RemoteAudioStream{conn: client})
	if _, err := player.Write(pcm); err != nil {
		t.Fatal(err)
	}
	player.Flush()
	finish()
	got := make([]byte, len(pcm))
	if n, err := output.Read(got); err != nil || n != len(pcm) || !bytes.Equal(got, pcm) {
		t.Fatalf("short audio after remote flush = (%d, %v, %x), want %x", n, err, got, pcm)
	}
}

// testMicWriteObserver exposes when the microphone attempts a framed write.
type testMicWriteObserver struct {
	net.Conn
	started chan struct{}
}

// Write signals the microphone frame header before entering the blocking connection.
func (c *testMicWriteObserver) Write(p []byte) (int, error) {
	if len(p) == 5 && p[0] == FrameAudio {
		c.started <- struct{}{}
	}
	return c.Conn.Write(p)
}

// testMicWaitingCapture models device shutdown waiting for its active data callback.
type testMicWaitingCapture struct {
	*AudioCapture
	callbackDone <-chan struct{}
}

// Close waits for the callback exactly as a capture driver may during shutdown.
func (c *testMicWaitingCapture) Close() error {
	<-c.callbackDone
	return nil
}

// testMicFailingSpeaker starts an in-flight microphone write before rejecting output.
type testMicFailingSpeaker struct {
	*audioBuffer
	beforeFailure func()
}

// Write arranges the concurrent callback and reports the failed output device.
func (p *testMicFailingSpeaker) Write([]byte) (int, error) {
	p.beforeFailure()
	return 0, io.ErrClosedPipe
}

func TestMicwire_OutputFailureUnblocksCaptureShutdown(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	writeStarted := make(chan struct{}, 1)
	callbackDone := make(chan struct{})
	var onAudio func([]byte)
	player := &testMicFailingSpeaker{
		audioBuffer: newAudioBuffer(),
		beforeFailure: func() {
			go func() {
				defer close(callbackDone)
				onAudio([]byte{0, 1})
			}()
			<-writeStarted
		},
	}
	server := &MicServer{
		newSpeaker: func(int, int) (LiveSpeaker, error) { return player, nil },
		newCapture: func(_ int, callback func([]byte)) (LiveMicrophone, error) {
			onAudio = callback
			return &testMicWaitingCapture{
				AudioCapture: &AudioCapture{disabled: true},
				callbackDone: callbackDone,
			}, nil
		},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.handleConn(&testMicWriteObserver{Conn: peer, started: writeStarted})
	}()
	if err := SpeakerHello(client, 24000); err != nil {
		t.Fatal(err)
	}
	if err := WriteFrame(client, FrameAudio, []byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	// Do not read the microphone frame or close the client: the server must unblock it.
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("speaker failure deadlocked capture shutdown on a blocked microphone write")
	}
	select {
	case <-callbackDone:
	default:
		t.Fatal("server exited before the microphone callback returned")
	}
}
