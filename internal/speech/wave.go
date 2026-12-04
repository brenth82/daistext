package speech

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

type waveOutput struct {
	file   *os.File
	format []byte
	size   uint64
}

var le = binary.LittleEndian

func (w *waveOutput) setFormat(format []byte) error {
	if len(format) < 16 || le.Uint16(format[12:]) == 0 {
		return errors.New("invalid WAV audio format")
	}
	if w.format != nil {
		if !bytes.Equal(w.format, format) {
			return errors.New("speech server changed WAV audio format between parts")
		}
		return nil
	}
	w.format = format
	_, err := w.file.Write(make([]byte, 28+len(format)+len(format)%2))
	return err
}

func (w *waveOutput) appendWAV(r io.Reader) error {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	if string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" {
		return errors.New("speech server did not return WAV audio")
	}
	remaining := int64(le.Uint32(header[4:])) - 4
	var format []byte
	for remaining >= 8 {
		if _, err := io.ReadFull(r, header[:8]); err != nil {
			return err
		}
		size := int64(le.Uint32(header[4:]))
		padded := size + size%2
		if padded > remaining-8 {
			return errors.New("invalid WAV chunk length")
		}
		switch string(header[:4]) {
		case "fmt ":
			if size < 16 || size > 1024 {
				return errors.New("invalid WAV format length")
			}
			format = make([]byte, size)
			if _, err := io.ReadFull(r, format); err != nil {
				return err
			}
		case "data":
			if err := w.setFormat(format); err != nil {
				return err
			}
			if size%int64(le.Uint16(format[12:])) != 0 {
				return errors.New("speech server returned an incomplete WAV audio frame")
			}
			return w.append(r, size)
		default:
			if _, err := io.CopyN(io.Discard, r, size); err != nil {
				return err
			}
		}
		if _, err := io.CopyN(io.Discard, r, padded-size); err != nil {
			return err
		}
		remaining -= 8 + padded
	}
	return errors.New("WAV audio has no sample data")
}

func (w *waveOutput) append(r io.Reader, size int64) error {
	if size == 0 {
		return errors.New("speech server returned empty audio")
	}
	if w.size+uint64(size)+uint64(len(w.format))+32 > math.MaxUint32 {
		return errors.New("speech exceeds the WAV file size limit; select fewer sections")
	}
	n, err := io.CopyN(w.file, r, size)
	w.size += uint64(n)
	return err
}

func (w *waveOutput) finish() error {
	if w.format == nil || w.size == 0 {
		return errors.New("speech server returned empty audio")
	}
	if w.size%uint64(le.Uint16(w.format[12:])) != 0 {
		return errors.New("speech server returned an incomplete WAV audio frame")
	}
	var header bytes.Buffer
	pad := w.size % 2
	if pad != 0 {
		if _, err := w.file.Write([]byte{0}); err != nil {
			return err
		}
	}
	header.WriteString("RIFF")
	binary.Write(&header, le, uint32(20+len(w.format)+len(w.format)%2)+uint32(w.size+pad))
	header.WriteString("WAVEfmt ")
	binary.Write(&header, le, uint32(len(w.format)))
	header.Write(w.format)
	if len(w.format)%2 != 0 {
		header.WriteByte(0)
	}
	header.WriteString("data")
	binary.Write(&header, le, uint32(w.size))
	if _, err := w.file.WriteAt(header.Bytes(), 0); err != nil {
		return fmt.Errorf("write the WAV header: %w", err)
	}
	return nil
}
