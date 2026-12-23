package api

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"strings"
)

type probedAudio struct {
	Format      string // "wav" | "flac" | "mp3"
	ContentType string // "audio/wav" | "audio/flac" | "audio/mpeg"
	Ext         string // ".wav" | ".flac" | ".mp3"
	DurationMs  int64  // > 0 when container header determines exact duration (WAV/FLAC)
}

type audioProbeError struct {
	Status  int
	Code    string
	Message string
}

func (e *audioProbeError) Error() string { return e.Message }

// sniffAudioMagicEarly performs a fast magic-number pre-check on the first bytes of an
// upload so non-audio payloads (PNG, PDF, MP4, text, etc.) abort immediately before
// writing up to 128 MiB to disk. Returns "" when more bytes are needed or unrecognized.
func sniffAudioMagicEarly(head []byte) (format string, definiteReject bool) {
	if len(head) == 0 {
		return "", false
	}
	if len(head) >= 12 && bytes.Equal(head[0:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WAVE")) {
		return "wav", false
	}
	if len(head) >= 4 && bytes.Equal(head[0:4], []byte("fLaC")) {
		return "flac", false
	}
	if len(head) >= 10 && bytes.Equal(head[0:3], []byte("ID3")) {
		return "mp3", false
	}
	if len(head) >= 4 && hasLeadingMPEGAudioHeader(head) {
		return "mp3", false
	}
	if len(head) >= 4096 {
		// Reject known non-WAV/FLAC/MP3 payloads immediately after inspecting the first 4 KiB.
		return "", true
	}
	return "", false
}

// probeUploadedAudioFile performs pure-Go container validation and exact duration extraction
// for WAV and FLAC (plus header sanity checks for MP3) directly on the spooled temp file.
func probeUploadedAudioFile(f *os.File, fileSize int64) (probedAudio, *audioProbeError) {
	if fileSize <= 0 {
		return probedAudio{}, &audioProbeError{
			Status:  422,
			Code:    "audio_decode_failed",
			Message: "uploaded audio file is empty",
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return probedAudio{}, &audioProbeError{
			Status:  422,
			Code:    "audio_decode_failed",
			Message: "failed to read uploaded audio",
		}
	}
	headLen := min(fileSize, 64<<10)
	head := make([]byte, headLen)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return probedAudio{}, &audioProbeError{
			Status:  422,
			Code:    "audio_decode_failed",
			Message: "failed to read audio header",
		}
	}
	head = head[:n]

	switch {
	case len(head) >= 12 && bytes.Equal(head[0:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WAVE")):
		return probeWAV(f, fileSize)
	case len(head) >= 4 && bytes.Equal(head[0:4], []byte("fLaC")):
		return probeFLAC(f, fileSize, head)
	case len(head) >= 3 && bytes.Equal(head[0:3], []byte("ID3")):
		return probeMP3WithID3(f, fileSize, head)
	case hasLeadingMPEGAudioHeader(head):
		return probeRawMP3(head)
	default:
		return probedAudio{}, &audioProbeError{
			Status:  415,
			Code:    "unsupported_audio_format",
			Message: "unsupported audio format; expected wav, flac, or mp3",
		}
	}
}

func probeWAV(f *os.File, fileSize int64) (probedAudio, *audioProbeError) {
	if fileSize < 44 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "WAV header is truncated"}
	}
	var (
		hasFmt        bool
		hasData       bool
		sampleRate    uint32
		byteRate      uint32
		blockAlign    uint16
		channels      uint16
		bitsPerSample uint16
		audioFormat   uint16
		dataSize      int64
	)
	offset := int64(12)
	var chunkHdr [8]byte
	for offset+8 <= fileSize {
		if _, err := f.ReadAt(chunkHdr[:], offset); err != nil {
			break
		}
		chunkID := string(chunkHdr[0:4])
		rawSize := binary.LittleEndian.Uint32(chunkHdr[4:8])
		payloadStart := offset + 8
		remaining := fileSize - payloadStart

		if chunkID == "fmt " {
			if rawSize < 16 || int64(rawSize) > remaining {
				return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "corrupt WAV fmt chunk"}
			}
			var fmtBuf [16]byte
			if _, err := f.ReadAt(fmtBuf[:], payloadStart); err != nil {
				return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "unable to read WAV fmt chunk"}
			}
			audioFormat = binary.LittleEndian.Uint16(fmtBuf[0:2])
			channels = binary.LittleEndian.Uint16(fmtBuf[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtBuf[4:8])
			byteRate = binary.LittleEndian.Uint32(fmtBuf[8:12])
			blockAlign = binary.LittleEndian.Uint16(fmtBuf[12:14])
			bitsPerSample = binary.LittleEndian.Uint16(fmtBuf[14:16])
			if channels == 0 || sampleRate == 0 || byteRate == 0 || blockAlign == 0 {
				return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "invalid WAV audio parameters"}
			}
			if (audioFormat == 1 || audioFormat == 3) && bitsPerSample == 0 {
				return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "invalid WAV bit depth"}
			}
			hasFmt = true
		} else if chunkID == "data" {
			if rawSize == 0 || remaining <= 0 {
				return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "WAV data chunk is empty"}
			}
			if rawSize == 0xFFFFFFFF {
				dataSize = remaining
			} else {
				if int64(rawSize) > remaining {
					return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "WAV data chunk is truncated"}
				}
				dataSize = int64(rawSize)
			}
			hasData = true
			if hasFmt {
				break
			}
		}

		if rawSize == 0xFFFFFFFF {
			break
		}
		step := int64(rawSize)
		if step%2 == 1 {
			step++
		}
		next := payloadStart + step
		if next <= offset {
			break
		}
		offset = next
	}

	if !hasFmt || !hasData {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "WAV file is missing required fmt or data chunk"}
	}

	var durMs int64
	if (audioFormat == 1 || audioFormat == 3 || audioFormat == 0xFFFE) && blockAlign > 0 {
		frames := float64(dataSize) / float64(blockAlign)
		durMs = int64(math.Round(frames * 1000.0 / float64(sampleRate)))
	} else {
		durMs = int64(math.Round(float64(dataSize) * 1000.0 / float64(byteRate)))
	}
	if durMs <= 0 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "WAV audio has zero duration"}
	}
	return probedAudio{
		Format:      "wav",
		ContentType: "audio/wav",
		Ext:         ".wav",
		DurationMs:  durMs,
	}, nil
}

func probeFLAC(f *os.File, fileSize int64, head []byte) (probedAudio, *audioProbeError) {
	if fileSize < 42 || len(head) < 42 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "FLAC STREAMINFO header is truncated"}
	}
	blockType := head[4] & 0x7F
	blockLen := (int(head[5]) << 16) | (int(head[6]) << 8) | int(head[7])
	if blockType != 0 || blockLen != 34 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "FLAC file missing valid STREAMINFO block"}
	}
	// STREAMINFO starts at byte 8; sampleRate (20b), channels-1 (3b), bps-1 (5b), totalSamples (36b) live at bytes 18..25.
	sampleRate := (uint32(head[18]) << 12) | (uint32(head[19]) << 4) | (uint32(head[20]) >> 4)
	channels := ((head[20] >> 1) & 0x07) + 1
	totalSamples := (uint64(head[21]&0x0F) << 32) |
		(uint64(head[22]) << 24) |
		(uint64(head[23]) << 16) |
		(uint64(head[24]) << 8) |
		uint64(head[25])
	if sampleRate == 0 || channels == 0 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "invalid FLAC STREAMINFO parameters"}
	}

	// Walk metadata blocks to confirm audio frames follow.
	offset := int64(4)
	var hdr [4]byte
	for {
		if offset+4 > fileSize {
			return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "FLAC metadata block is truncated"}
		}
		if _, err := f.ReadAt(hdr[:], offset); err != nil {
			return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "unable to read FLAC metadata block"}
		}
		isLast := (hdr[0] & 0x80) != 0
		mType := hdr[0] & 0x7F
		if mType == 127 {
			return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "corrupt FLAC metadata block type"}
		}
		mLen := (int64(hdr[1]) << 16) | (int64(hdr[2]) << 8) | int64(hdr[3])
		offset += 4 + mLen
		if offset > fileSize {
			return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "FLAC metadata block exceeds file size"}
		}
		if isLast {
			break
		}
	}
	if fileSize-offset < 2 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "FLAC file contains no audio frames"}
	}

	var durMs int64
	if totalSamples > 0 {
		durMs = int64(math.Round(float64(totalSamples) * 1000.0 / float64(sampleRate)))
	}
	return probedAudio{
		Format:      "flac",
		ContentType: "audio/flac",
		Ext:         ".flac",
		DurationMs:  durMs,
	}, nil
}

func probeMP3WithID3(f *os.File, fileSize int64, head []byte) (probedAudio, *audioProbeError) {
	if len(head) < 10 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "ID3 header is truncated"}
	}
	if head[3] == 0xFF || head[4] == 0xFF || (head[6]|head[7]|head[8]|head[9])&0x80 != 0 {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "corrupt ID3v2 header"}
	}
	tagSize := (int64(head[6]&0x7F) << 21) | (int64(head[7]&0x7F) << 14) | (int64(head[8]&0x7F) << 7) | int64(head[9]&0x7F)
	audioStart := 10 + tagSize
	if (head[5] & 0x10) != 0 {
		audioStart += 10 // ID3v2.4 footer
	}
	if audioStart+4 > fileSize {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "MP3 file contains no audio frames after ID3 tag"}
	}
	scanLen := min(fileSize-audioStart, 64<<10)
	buf := make([]byte, scanLen)
	if _, err := f.ReadAt(buf, audioStart); err != nil && err != io.EOF {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "unable to read MP3 frames"}
	}
	if !findMPEGAudioSync(buf) {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "no valid MPEG audio frame found after ID3 tag"}
	}
	return probedAudio{
		Format:      "mp3",
		ContentType: "audio/mpeg",
		Ext:         ".mp3",
	}, nil
}

func probeRawMP3(head []byte) (probedAudio, *audioProbeError) {
	if !findMPEGAudioSync(head) {
		return probedAudio{}, &audioProbeError{422, "audio_decode_failed", "corrupt MP3 frame header"}
	}
	return probedAudio{
		Format:      "mp3",
		ContentType: "audio/mpeg",
		Ext:         ".mp3",
	}, nil
}

func hasLeadingMPEGAudioHeader(b []byte) bool {
	// Skip optional zero padding that some MP3 encoders prepend before the first sync frame.
	i := 0
	for i < len(b) && i < 4096 && b[i] == 0x00 {
		i++
	}
	if len(b)-i < 4 {
		return false
	}
	return isValidMPEGFrameHeader(b[i], b[i+1], b[i+2], b[i+3], true)
}

func findMPEGAudioSync(buf []byte) bool {
	limit := min(len(buf)-3, 64<<10)
	for i := 0; i < limit; i++ {
		if buf[i] == 0xFF && isValidMPEGFrameHeader(buf[i], buf[i+1], buf[i+2], buf[i+3], false) {
			return true
		}
	}
	return false
}

func isValidMPEGFrameHeader(b0, b1, b2, _ byte, strictStart bool) bool {
	if b0 != 0xFF || (b1&0xE0) != 0xE0 {
		return false
	}
	version := (b1 >> 3) & 0x03
	layer := (b1 >> 1) & 0x03
	bitrateIdx := (b2 >> 4) & 0x0F
	sampleRateIdx := (b2 >> 2) & 0x03
	if version == 0x01 || layer == 0x00 || bitrateIdx == 0x0F || sampleRateIdx == 0x03 {
		return false
	}
	if strictStart && (bitrateIdx == 0x00 || layer != 0x01) {
		// Require concrete bitrate and MPEG Audio Layer III on raw headerless starts.
		return false
	}
	return true
}

func audioFormatFromContentType(ct string) string {
	base := strings.ToLower(strings.TrimSpace(ct))
	if semi := strings.IndexByte(base, ';'); semi >= 0 {
		base = strings.TrimSpace(base[:semi])
	}
	switch base {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "wav"
	case "audio/flac", "audio/x-flac":
		return "flac"
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	default:
		return ""
	}
}
