package observe

import "bytes"

const (
	maxSSEEventBytes     = 1 << 20
	maxSSELineBytes      = maxSSEEventBytes + 64
	maxSSEEventNameBytes = 128
	maxReuseBufCap       = 64 << 10
	maxJSONBytes         = 16 << 20
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

type sseParser struct {
	bomBuf        [3]byte
	bomLen        int
	bomDone       bool
	pendingCR     bool
	lineHasBytes  bool
	inComment     bool
	lineTooLong   bool
	eventTooLarge bool
	hasData       bool
	eventName     string
	lineBuf       []byte
	dataBuf       []byte
}

func (p *sseParser) feed(chunk []byte, onEvent func(event string, data []byte), onOversized func(event string)) {
	for _, b := range chunk {
		if !p.bomDone {
			if b == utf8BOM[p.bomLen] {
				p.bomBuf[p.bomLen] = b
				p.bomLen++
				if p.bomLen == len(utf8BOM) {
					p.bomDone = true
					p.bomLen = 0
				}
				continue
			}
			p.bomDone = true
			for i := 0; i < p.bomLen; i++ {
				p.feedByte(p.bomBuf[i], onEvent, onOversized)
			}
			p.bomLen = 0
		}
		p.feedByte(b, onEvent, onOversized)
	}
}

func (p *sseParser) feedByte(b byte, onEvent func(event string, data []byte), onOversized func(event string)) {
	if p.pendingCR {
		p.pendingCR = false
		if b == '\n' {
			return
		}
	}
	if b == '\r' || b == '\n' {
		p.finishLine(onEvent, onOversized)
		p.pendingCR = b == '\r'
		return
	}

	firstByte := !p.lineHasBytes
	p.lineHasBytes = true
	if p.inComment || p.lineTooLong || p.eventTooLarge {
		return
	}
	if firstByte && b == ':' {
		p.inComment = true
		return
	}
	if len(p.lineBuf) >= maxSSELineBytes {
		p.lineTooLong = true
		p.eventTooLarge = true
		p.lineBuf = nil
		p.dataBuf = nil
		p.hasData = false
		return
	}
	p.lineBuf = append(p.lineBuf, b)
}

func (p *sseParser) finishLine(onEvent func(event string, data []byte), onOversized func(event string)) {
	if !p.lineHasBytes {
		if p.eventTooLarge {
			onOversized(p.eventName)
		} else if p.hasData {
			onEvent(p.eventName, p.dataBuf)
		}
		p.eventTooLarge = false
		p.hasData = false
		p.eventName = ""
		p.dataBuf = shrinkOrReset(p.dataBuf)
		p.lineBuf = shrinkOrReset(p.lineBuf)
		p.inComment = false
		p.lineTooLong = false
		return
	}

	if !p.inComment && !p.lineTooLong && !p.eventTooLarge {
		field, value := parseSSEField(p.lineBuf)
		switch {
		case bytes.Equal(field, []byte("data")):
			extra := len(value)
			if p.hasData {
				extra++
			}
			if len(p.dataBuf)+extra > maxSSEEventBytes {
				p.eventTooLarge = true
				p.dataBuf = nil
				p.hasData = false
			} else {
				if p.hasData {
					p.dataBuf = append(p.dataBuf, '\n')
				}
				p.dataBuf = append(p.dataBuf, value...)
				p.hasData = true
			}
		case bytes.Equal(field, []byte("event")):
			if len(value) <= maxSSEEventNameBytes {
				p.eventName = string(value)
			} else {
				p.eventName = ""
			}
		}
	}

	p.lineBuf = shrinkOrReset(p.lineBuf)
	p.lineHasBytes = false
	p.inComment = false
	p.lineTooLong = false
}

func parseSSEField(line []byte) (field, value []byte) {
	field, value, ok := bytes.Cut(line, []byte{':'})
	if !ok {
		return line, nil
	}
	return field, bytes.TrimPrefix(value, []byte{' '})
}

func shrinkOrReset(buf []byte) []byte {
	if cap(buf) > maxReuseBufCap {
		return nil
	}
	return buf[:0]
}
