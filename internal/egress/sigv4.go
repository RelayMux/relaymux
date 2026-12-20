package egress

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type AWSCredentials struct {
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	SessionToken    string `json:"session_token"`
}

// SignAWSRequest signs a replayable HTTP request with AWS Signature Version 4.
// Single encoding uses the wire path's escaped segments once. Bedrock uses
// double encoding by default, retaining an escaped slash inside a model ARN.
func SignAWSRequest(req *http.Request, cred AWSCredentials, region, service string, now time.Time, singleEncoding bool) error {
	if req == nil || req.URL == nil || req.URL.Host == "" || !validHeaderSecret(cred.AccessKeyID) ||
		!validHeaderSecret(cred.SecretAccessKey) || region == "" || service == "" ||
		strings.ContainsAny(cred.AccessKeyID+region+service, "/, ") ||
		(cred.SessionToken != "" && !validHeaderSecret(cred.SessionToken)) {
		return fmt.Errorf("invalid AWS signature configuration")
	}
	payload := sha256.New()
	if req.Body != nil && req.Body != http.NoBody {
		if req.GetBody == nil {
			return fmt.Errorf("AWS signing requires a replayable body")
		}
		body, err := req.GetBody()
		if err != nil {
			return fmt.Errorf("cannot open AWS signing body")
		}
		_, err = io.Copy(payload, body)
		_ = body.Close()
		if err != nil {
			return fmt.Errorf("cannot hash AWS signing body")
		}
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	for _, name := range []string{"Authorization", "X-Amz-Date", "X-Amz-Security-Token", "X-Amz-Content-Sha256"} {
		req.Header.Del(name)
	}
	hashed := hex.EncodeToString(payload.Sum(nil))
	stamp := now.UTC().Format("20060102T150405Z")
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", hashed)
	if cred.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", cred.SessionToken)
	}
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	if singleEncoding {
		segments := strings.Split(path, "/")
		for i, segment := range segments {
			raw, err := url.PathUnescape(segment)
			if err != nil {
				return fmt.Errorf("invalid AWS signing path")
			}
			segments[i] = awsEncode(raw, false)
		}
		path = strings.Join(segments, "/")
	} else {
		path = awsEncode(path, true)
	}
	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return fmt.Errorf("invalid AWS signing query")
	}
	type encodedPair struct{ name, value string }
	var pairs []encodedPair
	for key, values := range query {
		for _, value := range values {
			pairs = append(pairs, encodedPair{awsEncode(key, false), awsEncode(value, false)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].name != pairs[j].name {
			return pairs[i].name < pairs[j].name
		}
		return pairs[i].value < pairs[j].value
	})
	queryFields := make([]string, len(pairs))
	for i, pair := range pairs {
		queryFields[i] = pair.name + "=" + pair.value
	}
	headers, signed := awsSigningHeaders(req)
	canonical := strings.Join([]string{req.Method, path, strings.Join(queryFields, "&"), headers, signed, hashed}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	day := stamp[:8]
	scope := strings.Join([]string{day, region, service, "aws4_request"}, "/")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", stamp, scope, hex.EncodeToString(digest[:])}, "\n")
	key := awsMAC([]byte("AWS4"+cred.SecretAccessKey), day)
	for _, component := range []string{region, service, "aws4_request"} {
		key = awsMAC(key, component)
	}
	signature := hex.EncodeToString(awsMAC(key, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+cred.AccessKeyID+"/"+scope+", SignedHeaders="+signed+", Signature="+signature)
	return nil
}

func awsSigningHeaders(req *http.Request) (string, string) {
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headers := map[string]string{"host": strings.ToLower(host)}
	for key, values := range req.Header {
		name := strings.ToLower(key)
		if name != "content-type" && !strings.HasPrefix(name, "x-amz-") {
			continue
		}
		var canon []string
		for _, value := range values {
			canon = append(canon, strings.Join(strings.Fields(value), " "))
		}
		headers[name] = strings.Join(canon, ",")
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var out strings.Builder
	for _, name := range names {
		out.WriteString(name + ":" + headers[name] + "\n")
	}
	return out.String(), strings.Join(names, ";")
}

func awsEncode(value string, keepSlash bool) string {
	const digits = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(value) {
		c := value[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.ContainsRune("-_.~", rune(c)) || (keepSlash && c == '/') {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		}
	}
	return b.String()
}

func awsMAC(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(value))
	return mac.Sum(nil)
}
