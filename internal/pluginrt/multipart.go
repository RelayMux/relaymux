package pluginrt

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"sort"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

func ValidateMultipart(m *MultipartInput) error {
	if m == nil || len(m.Files) > 32 || len(m.Fields) > 128 {
		return domain.ErrInvalidConfig
	}
	total := 0
	parts := len(m.Files)
	for k, values := range m.Fields {
		if !validPartLabel(k) {
			return domain.ErrInvalidConfig
		}
		parts += len(values)
		for _, v := range values {
			total += len(v)
		}
	}
	if parts == 0 || parts > 256 {
		return domain.ErrInvalidConfig
	}
	for _, f := range m.Files {
		if !validPartLabel(f.FieldName) || !validPartLabel(f.Filename) || strings.ContainsAny(f.Filename, "/\\") || f.DataBase64 == "" {
			return domain.ErrInvalidConfig
		}
		if _, _, err := mime.ParseMediaType(f.ContentType); err != nil || strings.ContainsAny(f.ContentType, "\r\n") {
			return domain.ErrInvalidConfig
		}
		total += base64.StdEncoding.DecodedLen(len(f.DataBase64)) - strings.Count(f.DataBase64, "=")
		if total > 32<<20 {
			return domain.ErrInvalidConfig
		}
		if _, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(f.DataBase64))); err != nil {
			return domain.ErrInvalidConfig
		}
	}
	if total > 32<<20 {
		return domain.ErrInvalidConfig
	}
	return nil
}

func validPartLabel(value string) bool {
	return value != "" && len(value) <= 255 && !strings.ContainsAny(value, "\r\n\x00")
}

func OpenMultipart(in *MultipartInput) (*io.PipeReader, string, error) {
	if err := ValidateMultipart(in); err != nil {
		return nil, "", err
	}
	rd, wr := io.Pipe()
	form := multipart.NewWriter(wr)
	kind := form.FormDataContentType()
	go func() {
		err := writeMultipart(form, in)
		if err == nil {
			err = form.Close()
		}
		_ = wr.CloseWithError(err)
	}()
	return rd, kind, nil
}

func writeMultipart(form *multipart.Writer, in *MultipartInput) error {
	keys := make([]string, 0, len(in.Fields))
	for key := range in.Fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, value := range in.Fields[key] {
			if err := form.WriteField(key, value); err != nil {
				return err
			}
		}
	}
	for _, f := range in.Files {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": f.FieldName, "filename": f.Filename}))
		h.Set("Content-Type", f.ContentType)
		part, err := form.CreatePart(h)
		if err != nil {
			return err
		}
		if _, err = io.Copy(part, base64.NewDecoder(base64.StdEncoding, strings.NewReader(f.DataBase64))); err != nil {
			return err
		}
	}
	return nil
}

func jsonNumbersAsStrings(raw []byte) ([]byte, error) {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var data any
	if err := d.Decode(&data); err != nil {
		return nil, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, domain.ErrInvalidConfig
	}
	return json.Marshal(stringifyNumbers(data))
}

func stringifyNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		return x.String()
	case map[string]any:
		for k, v := range x {
			x[k] = stringifyNumbers(v)
		}
	case []any:
		for i, v := range x {
			x[i] = stringifyNumbers(v)
		}
	}
	return v
}
