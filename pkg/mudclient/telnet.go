package mudclient

import (
	"bytes"
	"strings"
)

// Telnet protocol constants (RFC 854, RFC 885 EOR, GMCP option 201).
const (
	iac  byte = 255
	dont byte = 254
	do   byte = 253
	wont byte = 252
	will byte = 251
	sb   byte = 250
	ga   byte = 249
	se   byte = 240
	eor  byte = 239

	optEcho byte = 1
	optSGA  byte = 3
	optEOR  byte = 25
	optGMCP byte = 201
)

type telnetState int

const (
	tsData telnetState = iota
	tsIAC
	tsWill
	tsWont
	tsDo
	tsDont
	tsSB
	tsSBIAC
)

type telnetCallbacks struct {
	onText   func(string)
	onPrompt func()
	onGMCP   func(pkg, payload string)
	onReply  func([]byte)
	onEnable func(opt byte)
}

// telnetParser is a streaming RFC 854 + EOR + GMCP parser.
type telnetParser struct {
	state telnetState
	sbOpt byte
	sbBuf bytes.Buffer
	text  bytes.Buffer
	cb    telnetCallbacks
}

func (p *telnetParser) feed(chunk []byte) {
	for _, b := range chunk {
		switch p.state {
		case tsData:
			if b == iac {
				p.state = tsIAC
			} else {
				p.text.WriteByte(b)
			}
		case tsIAC:
			switch b {
			case iac:
				p.text.WriteByte(iac)
				p.state = tsData
			case will:
				p.state = tsWill
			case wont:
				p.state = tsWont
			case do:
				p.state = tsDo
			case dont:
				p.state = tsDont
			case sb:
				p.sbOpt = 0
				p.sbBuf.Reset()
				p.state = tsSB
			case eor, ga:
				p.flushText()
				if p.cb.onPrompt != nil {
					p.cb.onPrompt()
				}
				p.state = tsData
			default:
				p.state = tsData
			}
		case tsWill:
			p.handleWill(b)
			p.state = tsData
		case tsWont:
			p.state = tsData
		case tsDo:
			p.handleDo(b)
			p.state = tsData
		case tsDont:
			p.state = tsData
		case tsSB:
			if b == iac {
				p.state = tsSBIAC
			} else if p.sbOpt == 0 {
				p.sbOpt = b
			} else {
				p.sbBuf.WriteByte(b)
			}
		case tsSBIAC:
			switch b {
			case iac:
				p.sbBuf.WriteByte(iac)
				p.state = tsSB
			case se:
				p.flushText()
				if p.sbOpt == optGMCP && p.cb.onGMCP != nil {
					pkg, payload := splitGMCP(p.sbBuf.String())
					if pkg != "" {
						p.cb.onGMCP(pkg, payload)
					}
				}
				p.sbBuf.Reset()
				p.state = tsData
			default:
				p.state = tsData
			}
		}
	}
	p.flushText()
}

func (p *telnetParser) flushText() {
	if p.text.Len() == 0 {
		return
	}
	out := p.text.String()
	p.text.Reset()
	if p.cb.onText != nil {
		p.cb.onText(out)
	}
}

func (p *telnetParser) handleWill(opt byte) {
	switch opt {
	case optGMCP, optEOR, optSGA, optEcho:
		if p.cb.onReply != nil {
			p.cb.onReply([]byte{iac, do, opt})
		}
		if p.cb.onEnable != nil {
			p.cb.onEnable(opt)
		}
	default:
		if p.cb.onReply != nil {
			p.cb.onReply([]byte{iac, dont, opt})
		}
	}
}

func (p *telnetParser) handleDo(opt byte) {
	if p.cb.onReply != nil {
		p.cb.onReply([]byte{iac, wont, opt})
	}
}

func splitGMCP(raw string) (pkg, payload string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	idx := strings.IndexByte(raw, ' ')
	if idx < 0 {
		return raw, ""
	}
	return raw[:idx], strings.TrimSpace(raw[idx+1:])
}

// encodeGMCP frames one GMCP subnegotiation message, doubling any 0xFF bytes.
func encodeGMCP(pkg, payload string) []byte {
	var body bytes.Buffer
	body.WriteString(pkg)
	if payload != "" {
		body.WriteByte(' ')
		body.WriteString(payload)
	}
	out := make([]byte, 0, body.Len()+6)
	out = append(out, iac, sb, optGMCP)
	for _, b := range body.Bytes() {
		out = append(out, b)
		if b == iac {
			out = append(out, iac)
		}
	}
	out = append(out, iac, se)
	return out
}
