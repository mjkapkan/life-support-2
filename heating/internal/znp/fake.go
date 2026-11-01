package znp

import (
	"bufio"
	"encoding/binary"
	"io"
	"sync"
)

// Fake stands in for a ZBDongle-P and a few on/off plugs. It answers the MT
// requests Coordinator sends, from the same reading of the MT API, so it
// checks this package's plumbing, not its protocol constants. Tests and -sim
// use it.
type Fake struct {
	mu           sync.Mutex
	nv           map[uint16][]byte
	formed       bool
	Formations   int
	state        byte
	afRegistered bool
	plugs        []*FakePlug
}

type FakePlug struct {
	IEEE          uint64
	NWK           uint16
	Vendor, Model string
	On            bool
	Offline       bool
	joined        bool
}

func NewFake() *Fake { return &Fake{nv: map[uint16][]byte{}} }

// AddPlug adds a plug that joins the next time pairing is opened, and
// returns the short address it will have.
func (f *Fake) AddPlug(ieee uint64, vendor, model string) uint16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	nwk := uint16(ieee)&0x7FFF | 0x1000
	f.plugs = append(f.plugs, &FakePlug{IEEE: ieee, NWK: nwk, Vendor: vendor, Model: model})
	return nwk
}

// MarkJoined puts a plug on the network without pairing, as a real plug
// stays joined across a restart of the controller.
func (f *Fake) MarkJoined(ieee uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.byIEEE(ieee); p != nil {
		p.joined = true
	}
}

// Plug reports a plug's relay state.
func (f *Fake) Plug(ieee uint64) (on, joined bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.byIEEE(ieee); p != nil {
		return p.On, p.joined
	}
	return false, false
}

// SetOffline makes a plug stop answering, as if unplugged.
func (f *Fake) SetOffline(ieee uint64, off bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.byIEEE(ieee); p != nil {
		p.Offline = off
	}
}

func (f *Fake) byIEEE(ieee uint64) *FakePlug {
	for _, p := range f.plugs {
		if p.IEEE == ieee {
			return p
		}
	}
	return nil
}

func (f *Fake) byNWK(nwk uint16) *FakePlug {
	for _, p := range f.plugs {
		if p.NWK == nwk && p.joined {
			return p
		}
	}
	return nil
}

// Connect opens a new serial link to the stick and returns the host end.
func (f *Fake) Connect() io.ReadWriteCloser {
	hostR, stickW := io.Pipe()
	stickR, hostW := io.Pipe()
	go f.serve(bufio.NewReader(stickR), stickW)
	return &pipeEnd{r: hostR, w: hostW}
}

type pipeEnd struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (p *pipeEnd) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *pipeEnd) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *pipeEnd) Close() error {
	p.w.Close()
	return p.r.Close()
}

func (f *Fake) serve(r *bufio.Reader, w *io.PipeWriter) {
	defer w.Close()
	for {
		fr, err := readFrame(r)
		if err != nil {
			return
		}
		f.mu.Lock()
		out := f.handle(fr)
		f.mu.Unlock()
		for _, o := range out {
			if _, err := w.Write(o.encode()); err != nil {
				return
			}
		}
	}
}

func srsp(sub, cmd byte, d ...byte) Frame { return Frame{typeSRSP, sub, cmd, d} }
func areq(sub, cmd byte, d ...byte) Frame { return Frame{typeAREQ, sub, cmd, d} }

const fakeIEEE = 0x00124B0012345678

func (f *Fake) handle(fr Frame) []Frame {
	d := fr.Data
	if fr.Type == typeAREQ {
		if fr.Sub == subSYS && fr.Cmd == sysResetReq {
			f.state, f.afRegistered = 0, false
			if opt := f.nv[nvStartupOption]; len(opt) > 0 && opt[0]&0x02 != 0 {
				f.formed = false
				delete(f.nv, nvStartupOption)
			}
			return []Frame{areq(subSYS, sysResetInd, 0, 2, 1, 2, 7, 1)}
		}
		return nil
	}
	ok := []Frame{srsp(fr.Sub, fr.Cmd, 0)}
	switch uint16(fr.Sub)<<8 | uint16(fr.Cmd) {
	case subSYS<<8 | sysPing:
		return []Frame{srsp(subSYS, sysPing, 0x79, 0x01)}
	case subSYS<<8 | sysVersion:
		return []Frame{srsp(subSYS, sysVersion, 2, 1, 2, 7, 1, 0x7E, 0x2B, 0x34, 0x01)}
	case subSYS<<8 | sysNVRead:
		v, found := f.nv[le16(d)]
		if !found {
			return []Frame{srsp(subSYS, sysNVRead, 0x0A, 0)}
		}
		return []Frame{srsp(subSYS, sysNVRead, append([]byte{0, byte(len(v))}, v...)...)}
	case subSYS<<8 | sysNVWrite:
		f.nv[le16(d)] = append([]byte(nil), d[4:4+int(d[3])]...)
	case subSYS<<8 | sysNVItemInit:
		if _, found := f.nv[le16(d)]; !found {
			f.nv[le16(d)] = append([]byte(nil), d[5:5+int(d[4])]...)
			return []Frame{srsp(fr.Sub, fr.Cmd, 0x09)}
		}
	case subAPPCNF<<8 | appcnfBDBStartCommissioning:
		f.formed, f.state = true, devZBCoord
		f.Formations++
		return append(ok, areq(subZDO, zdoStateChangeInd, devZBCoord))
	case subZDO<<8 | zdoStartupFromApp:
		if !f.formed {
			return []Frame{srsp(fr.Sub, fr.Cmd, 2)}
		}
		f.state = devZBCoord
		return append(ok, areq(subZDO, zdoStateChangeInd, devZBCoord))
	case subAF<<8 | afRegister:
		if f.afRegistered {
			return []Frame{srsp(fr.Sub, fr.Cmd, 0xB8)}
		}
		f.afRegistered = true
	case subUTIL<<8 | utilGetDeviceInfo:
		info := binary.LittleEndian.AppendUint64([]byte{0}, fakeIEEE)
		return []Frame{srsp(fr.Sub, fr.Cmd, append(info, 0, 0, 0x07, f.state, 0)...)}
	case subZDO<<8 | zdoMgmtPermitJoinReq:
		out := append(ok, areq(subZDO, zdoMgmtPermitJoinRsp, 0, 0, 0))
		if d[3] == 0 || le16(d[1:]) != 0xFFFC {
			return out
		}
		for _, p := range f.plugs {
			if !p.joined && !p.Offline {
				p.joined = true
				ieee := binary.LittleEndian.AppendUint64(nil, p.IEEE)
				out = append(out,
					areq(subZDO, zdoTCDevInd, append(append([]byte{byte(p.NWK), byte(p.NWK >> 8)}, ieee...), 0, 0)...),
					areq(subZDO, zdoEndDeviceAnnceInd, append(append([]byte{byte(p.NWK), byte(p.NWK >> 8), byte(p.NWK), byte(p.NWK >> 8)}, ieee...), 0x8E)...))
			}
		}
		return out
	case subZDO<<8 | zdoActiveEPReq:
		if p := f.byNWK(le16(d[2:])); p != nil && !p.Offline {
			return append(ok, areq(subZDO, zdoActiveEPRsp, d[2], d[3], 0, d[2], d[3], 1, 1))
		}
	case subZDO<<8 | zdoSimpleDescReq:
		if p := f.byNWK(le16(d[2:])); p != nil && !p.Offline {
			// EP 1, HA profile, device 0x010A (on/off plug); in: Basic, Groups, On/Off; out: OTA
			desc := []byte{1, 0x04, 0x01, 0x0A, 0x01, 1, 3, 0x00, 0x00, 0x04, 0x00, 0x06, 0x00, 1, 0x19, 0x00}
			return append(ok, areq(subZDO, zdoSimpleDescRsp, append([]byte{d[2], d[3], 0, d[2], d[3], byte(len(desc))}, desc...)...))
		}
	case subZDO<<8 | zdoNwkAddrReq:
		if p := f.byIEEE(le64(d)); p != nil && p.joined && !p.Offline {
			return append(ok, areq(subZDO, zdoNwkAddrRsp, append(append([]byte{0}, d[:8]...), byte(p.NWK), byte(p.NWK>>8), 0, 0)...))
		}
	case subAF<<8 | afDataRequest:
		nwk, cluster, trans := le16(d), le16(d[4:]), d[6]
		p := f.byNWK(nwk)
		if p == nil || p.Offline {
			return append(ok, areq(subAF, afDataConfirm, 0xE9, 1, trans)) // MAC: no ACK
		}
		out := append(ok, areq(subAF, afDataConfirm, 0, 1, trans))
		if reply := p.zcl(cluster, d[10:10+int(d[9])]); reply != nil {
			msg := []byte{0, 0, byte(cluster), byte(cluster >> 8), byte(nwk), byte(nwk >> 8), 1, 1, 0, 120, 0, 0, 0, 0, 0, 0, byte(len(reply))}
			out = append(out, areq(subAF, afIncomingMsg, append(msg, reply...)...))
		}
		return out
	}
	return ok
}

func (p *FakePlug) zcl(cluster uint16, b []byte) []byte {
	z, ok := ParseZCL(b)
	if !ok {
		return nil
	}
	switch {
	case cluster == ClusterOnOff && !z.Global() && z.Cmd <= 2:
		p.On = z.Cmd == 1 || z.Cmd == 2 && !p.On
		return []byte{0x18, z.Seq, 0x0B, z.Cmd, 0} // default response: success
	case z.Global() && z.Cmd == CmdReadAttributes:
		resp := []byte{0x18, z.Seq, CmdReadAttrRsp}
		for i := 0; i+1 < len(z.Payload); i += 2 {
			id := le16(z.Payload[i:])
			resp = append(resp, byte(id), byte(id>>8))
			switch {
			case cluster == ClusterOnOff && id == AttrOnOff:
				v := byte(0)
				if p.On {
					v = 1
				}
				resp = append(resp, 0, 0x10, v)
			case cluster == ClusterBasic && id == AttrManufacturer:
				resp = append(append(resp, 0, 0x42, byte(len(p.Vendor))), p.Vendor...)
			case cluster == ClusterBasic && id == AttrModel:
				resp = append(append(resp, 0, 0x42, byte(len(p.Model))), p.Model...)
			default:
				resp = append(resp, 0x86) // unsupported attribute
			}
		}
		return resp
	case z.Global() && z.Cmd == 0x02: // write attributes
		return []byte{0x18, z.Seq, CmdWriteAttrRsp, 0}
	}
	return nil
}
