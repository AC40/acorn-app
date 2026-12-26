package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// s3Part is the size of the parts a file is sent in. S3 takes at most 10,000
// parts of at least 5 MB, so this is enough for 160 GB.
const s3Part = 16 * mb

// s3Place speaks the part of the S3 API that all vendors have: put, get, list,
// delete, and uploads in parts, signed with Signature Version 4, with the
// bucket in the path.
type s3Place struct {
	o      Offsite
	secret string
	client *http.Client
	now    func() time.Time
	part   int
	pause  time.Duration // before a second try
}

func newS3(o Offsite, secret string) *s3Place {
	if o.Region == "" {
		o.Region = "us-east-1"
	}
	return &s3Place{o: o, secret: secret, now: time.Now, part: s3Part, pause: time.Second, client: &http.Client{
		// No proxy: it would open the connection past the check of the address.
		Transport: &http.Transport{DialContext: offsiteDialer().DialContext, TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: 5 * time.Minute, ForceAttemptHTTP2: true, DisableCompression: true},
		// A signature is for one address; following a redirect cannot work.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (p *s3Place) Close() error { p.client.CloseIdleConnections(); return nil }

func (p *s3Place) key(name string) string {
	if f := strings.Trim(p.o.Folder, "/"); f != "" {
		return f + "/" + name
	}
	return name
}

// s3Escape is the escaping the signature asks for: all but letters, digits and -._~
func s3Escape(s string, slash bool) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 || c == '/' && slash {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmac256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// sign adds the Authorization header (AWS Signature Version 4).
func (p *s3Place) sign(req *http.Request, query string, body []byte) {
	sum := sha256.Sum256(body)
	at := p.now().UTC()
	req.Header.Set("X-Amz-Date", at.Format("20060102T150405Z"))
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(sum[:]))
	names := []string{"host"}
	for k := range req.Header {
		names = append(names, strings.ToLower(k))
	}
	slices.Sort(names)
	var heads strings.Builder
	for _, k := range names {
		v := req.Header.Get(k)
		if k == "host" {
			v = req.URL.Host
		}
		heads.WriteString(k + ":" + strings.TrimSpace(v) + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), query, heads.String(), signed, hex.EncodeToString(sum[:])}, "\n")
	day := at.Format("20060102")
	scope := day + "/" + p.o.Region + "/s3/aws4_request"
	hash := sha256.Sum256([]byte(canonical))
	key := hmac256(hmac256(hmac256(hmac256([]byte("AWS4"+p.secret), day), p.o.Region), "s3"), "aws4_request")
	sig := hmac256(key, "AWS4-HMAC-SHA256\n"+req.Header.Get("X-Amz-Date")+"\n"+scope+"\n"+hex.EncodeToString(hash[:]))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+p.o.AccessKey+"/"+scope+",SignedHeaders="+signed+",Signature="+hex.EncodeToString(sig))
}

// do sends one signed request; an answer that is no success is an error.
func (p *s3Place) do(ctx context.Context, method, key string, query url.Values, body []byte) (*http.Response, error) {
	u, err := url.Parse(p.o.Endpoint)
	if err != nil {
		return nil, err
	}
	u.Path = "/" + p.o.Bucket
	if key != "" {
		u.Path += "/" + key
	}
	u.RawPath = s3Escape(u.Path, true)
	names := make([]string, 0, len(query))
	for k := range query {
		names = append(names, k)
	}
	slices.Sort(names)
	for i, k := range names {
		names[i] = s3Escape(k, false) + "=" + s3Escape(query.Get(k), false)
	}
	u.RawQuery = strings.Join(names, "&")
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		sum := md5.Sum(body) // buckets that lock their files ask for it
		req.Header.Set("Content-Md5", base64.StdEncoding.EncodeToString(sum[:]))
	}
	p.sign(req, u.RawQuery, body)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return nil, s3Error(resp.StatusCode, b)
}

func s3Error(status int, body []byte) error {
	var e struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	_ = xml.Unmarshal(body, &e)
	switch {
	case e.Code == "InvalidAccessKeyId" || e.Code == "SignatureDoesNotMatch" || status == 401:
		return &Problem{"sign_in_failed", "The storage did not accept the access key.", "Check the access key, the secret key and the region."}
	case e.Code == "RequestTimeTooSkewed":
		return &Problem{"offsite_failed", "The clock of this server is wrong, so the storage refuses it.", "Set the clock of the server (NTP)."}
	case e.Code == "NoSuchBucket":
		return &Problem{"not_found", "There is no bucket with this name.", "Make the bucket first, or check its name and the address."}
	case e.Code == "AccessDenied" || status == 403:
		return &Problem{"not_allowed", "The access key may not do this in the bucket.", "It has to be allowed to list, read, write and delete."}
	case status/100 == 3 || e.Code == "AuthorizationHeaderMalformed":
		return &Problem{"invalid_input", "The bucket is in another region.", "Check the address and the region."}
	case e.Code == "NoSuchKey":
		return &Problem{"not_found", "The file is not there any more.", "Look at the list again."}
	}
	text := e.Message
	if text == "" {
		text = "status " + strconv.Itoa(status)
	}
	return &Problem{"offsite_failed", "The storage refused: " + strings.TrimSuffix(cut(text, 200), ".") + ".", "Try again. When it goes on, check the storage."}
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// again tries a call up to three times, for small faults on the way. Each call
// is one file or part, and sending it twice changes nothing.
func (p *s3Place) again(ctx context.Context, call func() error) error {
	for try := 1; ; try++ {
		err := call()
		var known *Problem
		if err == nil || try == 3 || ctx.Err() != nil || errors.As(err, &known) && known.Code != "offsite_failed" {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try) * p.pause):
		}
	}
}

// send is do for calls with a short answer.
func (p *s3Place) send(ctx context.Context, method, key string, query url.Values, body []byte) (head http.Header, answer []byte, err error) {
	err = p.again(ctx, func() error {
		resp, err := p.do(ctx, method, key, query, body)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		head = resp.Header
		answer, err = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		return err
	})
	return head, answer, err
}

func (p *s3Place) Put(ctx context.Context, name string, r io.Reader) (err error) {
	key, buf := p.key(name), make([]byte, p.part)
	n, err := io.ReadFull(r, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		_, _, err = p.send(ctx, "PUT", key, nil, buf[:n])
		return err
	}
	if err != nil {
		return err
	}
	_, b, err := p.send(ctx, "POST", key, url.Values{"uploads": {""}}, nil)
	if err != nil {
		return err
	}
	var start struct {
		UploadID string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(b, &start); err != nil || start.UploadID == "" {
		return errors.New("the storage does not take large files in parts")
	}
	defer func() {
		if err != nil { // the parts would stay there, unseen, and cost money
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_, _, _ = p.send(ctx, "DELETE", key, url.Values{"uploadId": {start.UploadID}}, nil)
		}
	}()
	type part struct {
		PartNumber int
		ETag       string
	}
	done := struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Part    []part
	}{}
	for i, last := 1, false; n > 0; i++ {
		head, _, err := p.send(ctx, "PUT", key, url.Values{"partNumber": {strconv.Itoa(i)}, "uploadId": {start.UploadID}}, buf[:n])
		if err != nil {
			return err
		}
		done.Part = append(done.Part, part{i, head.Get("Etag")})
		if last {
			break
		}
		n, err = io.ReadFull(r, buf)
		if last = err == io.EOF || err == io.ErrUnexpectedEOF; err != nil && !last {
			return err
		}
	}
	list, _ := xml.Marshal(done)
	_, b, err = p.send(ctx, "POST", key, url.Values{"uploadId": {start.UploadID}}, list)
	if err == nil && bytes.Contains(b, []byte("<Error>")) { // it can fail after it said 200
		err = s3Error(200, b)
	}
	return err
}

func (p *s3Place) Get(ctx context.Context, name string) (body io.ReadCloser, err error) {
	err = p.again(ctx, func() error {
		resp, err := p.do(ctx, "GET", p.key(name), nil, nil)
		if err == nil {
			body = resp.Body
		}
		return err
	})
	return body, err
}

func (p *s3Place) List(ctx context.Context) ([]Copy, error) {
	out, prefix, token := []Copy{}, p.key("acorn-"), ""
	for range 100 { // pages of up to 1000
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		_, b, err := p.send(ctx, "GET", "", q, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Contents []struct {
				Key  string
				Size int64
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		if err := xml.Unmarshal(b, &page); err != nil {
			return nil, errors.New("the answer is not from an S3 storage")
		}
		for _, c := range page.Contents {
			out = append(out, Copy{Name: strings.TrimPrefix(c.Key, strings.TrimSuffix(prefix, "acorn-")), Size: c.Size})
		}
		if token = page.NextContinuationToken; !page.IsTruncated || token == "" {
			break
		}
	}
	return out, nil
}

func (p *s3Place) Delete(ctx context.Context, name string) error {
	_, _, err := p.send(ctx, "DELETE", p.key(name), nil, nil)
	return err
}
