package znp

// Zigbee Cluster Library frames for the Basic (0x0000) and On/Off (0x0006) clusters.

const (
	ClusterBasic = 0x0000
	ClusterOnOff = 0x0006

	AttrOnOff         = 0x0000 // On/Off: bool
	AttrStartUpOnOff  = 0x4003 // On/Off: enum8, state after power returns
	AttrManufacturer  = 0x0004 // Basic: string
	AttrModel         = 0x0005 // Basic: string
	TypeEnum8         = 0x30
	CmdReadAttributes = 0x00
	CmdReadAttrRsp    = 0x01
	CmdWriteAttrRsp   = 0x04
	CmdReport         = 0x0A
)

// ZCL is a parsed frame. Control bit 3 is set on frames from a server
// (the plug) to a client (us).
type ZCL struct {
	Control, Seq, Cmd byte
	Payload           []byte
}

func ParseZCL(b []byte) (ZCL, bool) {
	if len(b) < 3 {
		return ZCL{}, false
	}
	f := ZCL{Control: b[0]}
	if f.Control&0x04 != 0 { // manufacturer-specific: 2-byte code follows
		if len(b) < 5 {
			return ZCL{}, false
		}
		b = b[2:]
	}
	f.Seq, f.Cmd, f.Payload = b[1], b[2], b[3:]
	return f, true
}

// Global reports whether the frame is a profile-wide command (read, report...)
// rather than a cluster-specific one.
func (f ZCL) Global() bool { return f.Control&0x03 == 0 }

// OnOff is the cluster command that switches a plug.
func OnOff(seq byte, on bool) []byte {
	var cmd byte
	if on {
		cmd = 1
	}
	return []byte{0x01, seq, cmd}
}

func ReadAttributes(seq byte, ids ...uint16) []byte {
	b := []byte{0x00, seq, CmdReadAttributes}
	for _, id := range ids {
		b = append(b, byte(id), byte(id>>8))
	}
	return b
}

func WriteAttribute(seq byte, id uint16, typ byte, v []byte) []byte {
	return append([]byte{0x00, seq, 0x02, byte(id), byte(id >> 8), typ}, v...)
}

// Attr is one attribute from a read response or a report.
type Attr struct {
	ID     uint16
	Status byte
	Type   byte
	Value  []byte
}

// ParseAttributes decodes a read-attributes response (withStatus) or a report.
// It stops at the first attribute of a type it cannot size.
func ParseAttributes(p []byte, withStatus bool) []Attr {
	var out []Attr
	for len(p) >= 3 {
		a := Attr{ID: le16(p)}
		p = p[2:]
		if withStatus {
			a.Status, p = p[0], p[1:]
			if a.Status != 0 {
				out = append(out, a)
				continue
			}
		}
		if len(p) < 1 {
			break
		}
		a.Type, p = p[0], p[1:]
		n := typeLen(a.Type, p)
		if n < 0 || n > len(p) {
			break
		}
		a.Value, p = p[:n], p[n:]
		out = append(out, a)
	}
	return out
}

func typeLen(t byte, v []byte) int {
	switch {
	case t >= 0x08 && t <= 0x0F: // data8..data64
		return int(t - 0x07)
	case t == 0x10, t == 0x30: // bool, enum8
		return 1
	case t >= 0x18 && t <= 0x1F: // bitmap8..64
		return int(t - 0x17)
	case t >= 0x20 && t <= 0x27: // uint8..64
		return int(t - 0x1F)
	case t >= 0x28 && t <= 0x2F: // int8..64
		return int(t - 0x27)
	case t == 0x31, t == 0x38: // enum16, semi-precision float
		return 2
	case t == 0x39, t == 0xE0, t == 0xE1, t == 0xE2: // float, time of day, date, UTC
		return 4
	case t == 0x41, t == 0x42: // octet and character string
		if len(v) < 1 {
			return -1
		}
		if v[0] == 0xFF { // invalid string
			return 1
		}
		return 1 + int(v[0])
	}
	return -1
}

// String returns a character-string attribute value.
func (a Attr) String() string {
	if a.Type != 0x42 || len(a.Value) < 1 || a.Value[0] == 0xFF {
		return ""
	}
	return string(a.Value[1:])
}
