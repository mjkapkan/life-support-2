package znp

import (
	"bufio"
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestFrameRoundTrip(t *testing.T) {
	in := Frame{typeSREQ, subZDO, zdoMgmtPermitJoinReq, []byte{0x0F, 0xFC, 0xFF, 60, 1}}
	enc := in.encode()
	// SYS_PING has a well-known encoding: FE 00 21 01 20.
	if got := (Frame{typeSREQ, subSYS, sysPing, nil}).encode(); !bytes.Equal(got, []byte{0xFE, 0x00, 0x21, 0x01, 0x20}) {
		t.Fatalf("ping encodes as % X", got)
	}
	bad := slices.Clone(enc)
	bad[len(bad)-1] ^= 0xFF
	stream := append(append([]byte{0x00, 0x13}, bad...), enc...) // noise, a corrupt frame, a good one
	f, err := readFrame(bufio.NewReader(bytes.NewReader(stream)))
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != in.Type || f.Sub != in.Sub || f.Cmd != in.Cmd || !bytes.Equal(f.Data, in.Data) {
		t.Fatalf("decoded %+v, want %+v", f, in)
	}
}

var testNet = Network{Channel: 15, PanID: 0x1A62, ExtPanID: [8]byte{1, 2, 3, 4, 5, 6, 7, 8}, Key: [16]byte{9}}

func startFake(t *testing.T, f *Fake) *Coordinator {
	t.Helper()
	rw := f.Connect()
	t.Cleanup(func() { rw.Close() })
	z := New(rw, t.Logf)
	if err := z.Start(testNet); err != nil {
		t.Fatal(err)
	}
	return z
}

func TestStartFormsOnceThenRestores(t *testing.T) {
	f := NewFake()
	z := startFake(t, f)
	if f.Formations != 1 || z.IEEE != fakeIEEE {
		t.Fatalf("formations %d, IEEE %016X", f.Formations, z.IEEE)
	}
	startFake(t, f) // a restart finds the network in NV
	if f.Formations != 1 {
		t.Fatalf("network formed again on restart (%d formations)", f.Formations)
	}
	other := testNet
	other.PanID++
	z = New(f.Connect(), t.Logf)
	if err := z.Start(other); err != nil || f.Formations != 2 {
		t.Fatalf("changed PAN ID: %v, %d formations", err, f.Formations)
	}
}

func TestPairInterviewSwitch(t *testing.T) {
	f := NewFake()
	const ieee = 0x000D6FFFFE0A0B0C
	f.AddPlug(ieee, "IKEA of Sweden", "TRETAKT Smart plug")
	z := startFake(t, f)
	if err := z.PermitJoin(60); err != nil {
		t.Fatal(err)
	}
	var ann Announce
	for ann.IEEE == 0 {
		select {
		case ev := <-z.Events():
			if a, ok := ev.(Announce); ok {
				ann = a
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no announce after permit join")
		}
	}
	if ann.IEEE != ieee {
		t.Fatalf("announce from %016X", ann.IEEE)
	}
	eps, err := z.ActiveEndpoints(ann.NWK)
	if err != nil || !bytes.Equal(eps, []byte{1}) {
		t.Fatalf("endpoints %v, %v", eps, err)
	}
	d, err := z.SimpleDescriptor(ann.NWK, 1)
	if err != nil || d.Profile != 0x0104 || !slices.Contains(d.In, ClusterOnOff) {
		t.Fatalf("descriptor %+v, %v", d, err)
	}
	if nwk, err := z.NwkAddr(ieee); err != nil || nwk != ann.NWK {
		t.Fatalf("nwk lookup %04X, %v", nwk, err)
	}

	if err := z.Send(ann.NWK, 1, ClusterOnOff, OnOff(7, true)); err != nil {
		t.Fatal(err)
	}
	if on, _ := f.Plug(ieee); !on {
		t.Fatal("plug did not switch on")
	}
	if err := z.Send(ann.NWK, 1, ClusterBasic, ReadAttributes(8, AttrManufacturer, AttrModel, 0x0099)); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case ev := <-z.Events():
			m, ok := ev.(Message)
			if !ok || m.Cluster != ClusterBasic {
				continue
			}
			zf, _ := ParseZCL(m.Data)
			attrs := ParseAttributes(zf.Payload, true)
			if zf.Seq != 8 || len(attrs) != 3 || attrs[0].String() != "IKEA of Sweden" || attrs[1].String() != "TRETAKT Smart plug" || attrs[2].Status != 0x86 {
				t.Fatalf("read response %+v %+v", zf, attrs)
			}
			f.SetOffline(ieee, true)
			var se StatusError
			if err := z.Send(ann.NWK, 1, ClusterOnOff, OnOff(9, false)); !errors.As(err, &se) || se != 0xE9 {
				t.Fatalf("send to offline plug: %v", err)
			}
			return
		case <-time.After(2 * time.Second):
			t.Fatal("no read attributes response")
		}
	}
}

func TestParseAttributesReport(t *testing.T) {
	// A report carries no status byte: OnOff = true, then a uint16 attribute.
	got := ParseAttributes([]byte{0x00, 0x00, 0x10, 0x01, 0x03, 0x40, 0x21, 0x34, 0x12}, false)
	if len(got) != 2 || got[0].Value[0] != 1 || le16(got[1].Value) != 0x1234 {
		t.Fatalf("%+v", got)
	}
}

func TestProbeChangesNothing(t *testing.T) {
	f := NewFake()
	rw := f.Connect()
	defer rw.Close()
	p, err := New(rw, t.Logf).Probe()
	if err != nil || p.Product != 1 || p.Configured || p.IEEE != fakeIEEE {
		t.Fatalf("fresh stick: %+v, %v", p, err)
	}
	if f.Formations != 0 || len(f.nv) != 0 {
		t.Fatalf("probe wrote to the stick: %d formations, NV %v", f.Formations, f.nv)
	}
	startFake(t, f)
	rw2 := f.Connect()
	defer rw2.Close()
	if p, err = New(rw2, t.Logf).Probe(); err != nil || !p.Configured || p.PanID != testNet.PanID || p.Channels != 1<<testNet.Channel {
		t.Fatalf("after forming: %+v, %v", p, err)
	}
}
