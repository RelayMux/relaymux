package protocol

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"mime"
	"time"
	"unicode/utf8"

	"github.com/RelayMux/relaymux/internal/domain"
)

const maxAWSFrameBytes = 16 << 20
const maxAWSHeaderBytes = 128 << 10

type AWSEventFrame struct {
	Headers map[string]any
	Payload []byte
}

// ReadAWSEventFrame reads one CRC-checked AWS EventStream frame, even if
// headers, payload and checksum are delivered in separate network reads.
func ReadAWSEventFrame(r io.Reader) (AWSEventFrame, error) {
	var prelude [12]byte
	if _, err := io.ReadFull(r, prelude[:]); err != nil {
		return AWSEventFrame{}, err
	}
	if crc32.ChecksumIEEE(prelude[:8]) != binary.BigEndian.Uint32(prelude[8:]) {
		return AWSEventFrame{}, fmt.Errorf("invalid AWS EventStream prelude checksum")
	}
	total := int(binary.BigEndian.Uint32(prelude[:4]))
	headers := int(binary.BigEndian.Uint32(prelude[4:8]))
	if total < 16 || total > maxAWSFrameBytes || headers > maxAWSHeaderBytes || headers > total-16 {
		return AWSEventFrame{}, fmt.Errorf("invalid AWS EventStream frame bounds")
	}
	tail := make([]byte, total-12)
	if _, err := io.ReadFull(r, tail); err != nil {
		return AWSEventFrame{}, err
	}
	body, checksum := tail[:len(tail)-4], tail[len(tail)-4:]
	crc := crc32.Update(crc32.ChecksumIEEE(prelude[:]), crc32.IEEETable, body)
	if crc != binary.BigEndian.Uint32(checksum) {
		return AWSEventFrame{}, fmt.Errorf("invalid AWS EventStream message checksum")
	}
	fields, err := readAWSHeaders(body[:headers])
	if err != nil {
		return AWSEventFrame{}, err
	}
	return AWSEventFrame{Headers: fields, Payload: body[headers:]}, nil
}

func readAWSHeaders(raw []byte) (map[string]any, error) {
	r := bytes.NewReader(raw)
	fields := make(map[string]any)
	for r.Len() > 0 {
		n, _ := r.ReadByte()
		name := make([]byte, n)
		if n == 0 {
			return nil, fmt.Errorf("empty AWS EventStream header name")
		}
		if _, err := io.ReadFull(r, name); err != nil || !utf8.Valid(name) {
			return nil, fmt.Errorf("invalid AWS EventStream header name")
		}
		if _, ok := fields[string(name)]; ok {
			return nil, fmt.Errorf("duplicate AWS EventStream header")
		}
		typ, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		value, err := readAWSValue(r, typ)
		if err != nil {
			return nil, err
		}
		fields[string(name)] = value
	}
	return fields, nil
}

func readAWSValue(r *bytes.Reader, typ byte) (any, error) {
	var n int
	switch typ {
	case 0:
		return true, nil
	case 1:
		return false, nil
	case 2:
		n = 1
	case 3:
		n = 2
	case 4:
		n = 4
	case 5, 8:
		n = 8
	case 6, 7:
		var size uint16
		if err := binary.Read(r, binary.BigEndian, &size); err != nil {
			return nil, err
		}
		n = int(size)
	case 9:
		n = 16
	default:
		return nil, fmt.Errorf("unknown AWS EventStream header type")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	switch typ {
	case 2:
		return int8(b[0]), nil
	case 3:
		return int16(binary.BigEndian.Uint16(b)), nil
	case 4:
		return int32(binary.BigEndian.Uint32(b)), nil
	case 5:
		return int64(binary.BigEndian.Uint64(b)), nil
	case 7:
		if !utf8.Valid(b) {
			return nil, fmt.Errorf("invalid AWS EventStream header text")
		}
		return string(b), nil
	case 8:
		return time.UnixMilli(int64(binary.BigEndian.Uint64(b))), nil
	case 9:
		return [16]byte(b), nil
	}
	return b, nil
}

// InferenceStream projects Bedrock's EventStream into the existing SSE relay.
// It does not buffer the response beyond one bounded frame or spawn a reader.
func InferenceStream(p domain.Provider, body io.Reader, contentType string) (io.Reader, error) {
	if !bedrockBinary(p) {
		return body, nil
	}
	kind, _, err := mime.ParseMediaType(contentType)
	if err != nil || kind != "application/vnd.amazon.eventstream" {
		return nil, fmt.Errorf("expected AWS EventStream content")
	}
	return &bedrockEventReader{body: body, invoke: p.OutboundProfile.BedrockAPI() == "invoke"}, nil
}

type bedrockEventReader struct {
	body     io.Reader
	out      bytes.Buffer
	invoke   bool
	finished bool
}

func (r *bedrockEventReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.out.Len() > 0 {
		return r.out.Read(p)
	}
	frame, err := ReadAWSEventFrame(r.body)
	if err != nil {
		if err == io.EOF && !r.finished {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	if frame.Headers[":message-type"] != "event" {
		return 0, fmt.Errorf("AWS EventStream returned an upstream error")
	}
	event, _ := frame.Headers[":event-type"].(string)
	if event == "" {
		return 0, fmt.Errorf("missing AWS EventStream event type")
	}
	raw := frame.Payload
	if r.invoke {
		var chunk struct {
			Bytes []byte `json:"bytes"`
		}
		if event != "chunk" || json.Unmarshal(raw, &chunk) != nil || len(chunk.Bytes) == 0 {
			return 0, fmt.Errorf("invalid Bedrock InvokeModel chunk")
		}
		var envelope struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(chunk.Bytes, &envelope) != nil || envelope.Type == "" || envelope.Type == "error" {
			return 0, fmt.Errorf("invalid Bedrock InvokeModel event")
		}
		raw, event = chunk.Bytes, envelope.Type
		if event == "message_stop" {
			r.finished = true
		}
	} else if event == "metadata" {
		r.finished = true
	}
	if len(event) > 128 || bytes.IndexAny([]byte(event), "\n\r") >= 0 {
		return 0, fmt.Errorf("invalid Bedrock event name")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return 0, fmt.Errorf("invalid Bedrock EventStream JSON")
	}
	r.out.WriteString("event: " + event + "\ndata: ")
	r.out.Write(compact.Bytes())
	r.out.WriteString("\n\n")
	return r.out.Read(p)
}
