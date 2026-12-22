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

func (p *sseParser) feed(chunk []byte, onEvent func(event string, data []byte), onOversized func()) {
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
			if p.bomLen > 0 {
				n := p.bomLen
				p.bomLen = 0
				for i := 0; i < n; i++ {
					p.feedByte(p.bomBuf[i], onEvent, onOversized)
				}
			}
		}
		p.feedByte(b, onEvent, onOversized)
	}
}

func (p *sseParser) feedByte(b byte, onEvent func(event string, data []byte), onOversized func()) {
	if p.pendingCR {
		p.pendingCR = false
		if b == '\n' {
			return
		}
	}
	if b == '\r' {
		p.finishLine(onEvent, onOversized)
		p.pendingCR = true
		return
	}
	if b == '\n' {
		p.finishLine(onEvent, onOversized)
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

func (p *sseParser) finishLine(onEvent func(event string, data []byte), onOversized func()) {
	if !p.lineHasBytes {
		if p.eventTooLarge {
			onOversized()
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

func (p *sseParser) hasPending() bool {
	return p.eventTooLarge || p.hasData || p.lineHasBytes || p.bomLen > 0
}

func (p *sseParser) flushEOF(onEvent func(event string, data []byte), onOversized func()) {
	if p.eventTooLarge {
		onOversized()
		return
	}

	eventName := p.eventName
	hasData := p.hasData
	var data []byte
	if hasData {
		data = append([]byte(nil), p.dataBuf...)
	}

	var trailing []byte
	if !p.bomDone && p.bomLen > 0 {
		trailing = p.bomBuf[:p.bomLen]
	} else if p.lineHasBytes && !p.inComment && !p.lineTooLong {
		trailing = p.lineBuf
	}

	if len(trailing) > 0 && trailing[0] != ':' {
		field, value := parseSSEField(trailing)
		switch {
		case bytes.Equal(field, []byte("data")):
			extra := len(value)
			if hasData {
				extra++
			}
			if len(data)+extra > maxSSEEventBytes {
				onOversized()
				return
			}
			if hasData {
				data = append(data, '\n')
			}
			data = append(data, value...)
			hasData = true
		case bytes.Equal(field, []byte("event")):
			if len(value) <= maxSSEEventNameBytes {
				eventName = string(value)
			} else {
				eventName = ""
			}
		}
	}

	if hasData {
		onEvent(eventName, data)
	}
}

func parseSSEField(line []byte) (field []byte, value []byte) {
	idx := bytes.IndexByte(line, ':')
	if idx < 0 {
		return line, nil
	}
	field = line[:idx]
	value = line[idx+1:]
	if len(value) > 0 && value[0] == ' ' {
		value = value[1:]
	}
	return field, value
}

func shrinkOrReset(buf []byte) []byte {
	if cap(buf) > maxReuseBufCap {
		return nil
	}
	return buf[:0]
}
