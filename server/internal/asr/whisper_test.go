package asr

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordedRequest 记录 httptest handler 收到的请求，供测试断言在主 goroutine 里完成。
// handler 跑在独立 goroutine，只记录、统一回主 goroutine 断言。
type recordedRequest struct {
	mu             sync.Mutex
	hits           int
	method         string
	path           string
	auth           string
	contentType    string
	model          string
	language       string
	responseFormat string
	fileName       string
	fileContent    string
	parseErr       error
}

type recordedSnapshot struct {
	hits           int
	method         string
	path           string
	auth           string
	contentType    string
	model          string
	language       string
	responseFormat string
	fileName       string
	fileContent    string
	parseErr       error
}

func (r *recordedRequest) snapshot() recordedSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return recordedSnapshot{hits: r.hits, method: r.method, path: r.path, auth: r.auth, contentType: r.contentType, model: r.model, language: r.language, responseFormat: r.responseFormat, fileName: r.fileName, fileContent: r.fileContent, parseErr: r.parseErr}
}

func (r *recordedRequest) handler(respond func(w http.ResponseWriter)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		rec := recordedRequest{method: req.Method, path: req.URL.Path, auth: req.Header.Get("Authorization"), contentType: req.Header.Get("Content-Type")}
		if err := req.ParseMultipartForm(1 << 20); err != nil {
			rec.parseErr = err
		} else {
			rec.model = req.FormValue("model")
			rec.language = req.FormValue("language")
			rec.responseFormat = req.FormValue("response_format")
			f, header, err := req.FormFile("file")
			if err != nil {
				rec.parseErr = err
			} else {
				rec.fileName = header.Filename
				b, _ := io.ReadAll(f)
				_ = f.Close()
				rec.fileContent = string(b)
			}
		}
		r.mu.Lock()
		r.hits++
		r.method, r.path, r.auth, r.contentType = rec.method, rec.path, rec.auth, rec.contentType
		r.model, r.language, r.responseFormat = rec.model, rec.language, rec.responseFormat
		r.fileName, r.fileContent, r.parseErr = rec.fileName, rec.fileContent, rec.parseErr
		r.mu.Unlock()
		respond(w)
	}
}

func newTestServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func TestWhisperTranscribeSuccess(t *testing.T) {
	rec := &recordedRequest{}
	srv := newTestServer(t, rec.handler(func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"text\":\"  你好世界  \"}"))
	}))
	cfg := Config{Provider: "whisper", APIKey: "test-key-123", BaseURL: srv.URL, Model: "whisper-large-v3", Language: "zh"}
	p := NewWhisperProvider(cfg)
	text, err := p.Transcribe(context.Background(), []byte("fake-audio"), "hello.wav")
	if err != nil {
		t.Fatalf("Transcribe 期望无 error，实际 %v", err)
	}
	if text != "你好世界" {
		t.Fatalf("期望文本 %q（实现 TrimSpace，whisper.go:123），实际 %q", "你好世界", text)
	}
	snap := rec.snapshot()
	if snap.hits != 1 {
		t.Fatalf("期望 handler 被调用 1 次，实际 %d 次", snap.hits)
	}
	if snap.parseErr != nil {
		t.Fatalf("handler 解析 multipart 失败: %v", snap.parseErr)
	}
	if snap.method != http.MethodPost {
		t.Errorf("期望 POST（whisper.go:83），实际 %s", snap.method)
	}
	if snap.path != "/audio/transcriptions" {
		t.Errorf("期望路径 /audio/transcriptions（whisper.go:82），实际 %s", snap.path)
	}
	if snap.auth != "Bearer test-key-123" {
		t.Errorf("期望 Authorization %q（whisper.go:89-91），实际 %q", "Bearer test-key-123", snap.auth)
	}
	if !strings.Contains(snap.contentType, "multipart/form-data") {
		t.Errorf("期望 multipart Content-Type（whisper.go:88），实际 %q", snap.contentType)
	}
	if snap.model != "whisper-large-v3" {
		t.Errorf("期望表单 model（whisper.go:68），实际 %q", snap.model)
	}
	if snap.language != "zh" {
		t.Errorf("期望表单 language（whisper.go:73-75），实际 %q", snap.language)
	}
	if snap.responseFormat != "json" {
		t.Errorf("期望 response_format=json（whisper.go:76），实际 %q", snap.responseFormat)
	}
	if snap.fileName != "hello.wav" {
		t.Errorf("期望 file 文件名 hello.wav（whisper.go:59），实际 %q", snap.fileName)
	}
	if snap.fileContent != "fake-audio" {
		t.Errorf("期望文件内容 fake-audio，实际 %q", snap.fileContent)
	}
}

func TestWhisperTranscribeDefaults(t *testing.T) {
	rec := &recordedRequest{}
	srv := newTestServer(t, rec.handler(func(w http.ResponseWriter) { _, _ = w.Write([]byte("{\"text\":\"ok\"}")) }))
	// Model 空默认 whisper-1（whisper.go:28-30）；filename 空默认 audio.wav（whisper.go:51-53）；无 key 不带 Authorization（whisper.go:89-91）。
	p := NewWhisperProvider(Config{BaseURL: srv.URL})
	text, err := p.Transcribe(context.Background(), []byte("x"), "")
	if err != nil || text != "ok" {
		t.Fatalf("期望 (ok, nil)，实际 (%q, %v)", text, err)
	}
	snap := rec.snapshot()
	if snap.model != "whisper-1" {
		t.Errorf("期望默认 model whisper-1，实际 %q", snap.model)
	}
	if snap.fileName != "audio.wav" {
		t.Errorf("期望默认文件名 audio.wav，实际 %q", snap.fileName)
	}
	if snap.auth != "" {
		t.Errorf("期望无 Authorization 头，实际 %q", snap.auth)
	}
	if snap.language != "" {
		t.Errorf("未配 language 时期望无该字段（whisper.go:73），实际 %q", snap.language)
	}
}

func TestWhisperTranscribeErrors(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantSub string
	}{
		{"500 状态码", http.StatusInternalServerError, "upstream boom", "asr upstream returned status 500: upstream boom"},
		{"401 状态码", http.StatusUnauthorized, "{\"error\":{\"message\":\"bad key\"}}", "asr upstream returned status 401"},
		{"200 非法 JSON", http.StatusOK, "not-json", "failed to parse json response"},
		{"200 error 字段", http.StatusOK, "{\"error\":{\"message\":\"invalid api key\"}}", "asr api error: invalid api key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			p := NewWhisperProvider(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
			// 不得 panic：错误路径都以 error 返回（whisper.go:104-121）。
			text, err := p.Transcribe(context.Background(), []byte("audio"), "a.wav")
			if err == nil {
				t.Fatalf("期望 error 包含 %q，实际 text=%q err=nil", tc.wantSub, text)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("期望 error 包含 %q，实际 %q", tc.wantSub, err.Error())
			}
			if text != "" {
				t.Fatalf("期望 error 时文本为空，实际 %q", text)
			}
		})
	}
}

func TestWhisperTranscribeEmptyAudio(t *testing.T) {
	rec := &recordedRequest{}
	srv := newTestServer(t, rec.handler(func(w http.ResponseWriter) { _, _ = w.Write([]byte("{\"text\":\"x\"}")) }))
	p := NewWhisperProvider(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
	text, err := p.Transcribe(context.Background(), nil, "a.wav")
	if err == nil || !strings.Contains(err.Error(), "audio data is empty") {
		t.Fatalf("期望 audio data is empty（whisper.go:48-50），实际 text=%q err=%v", text, err)
	}
	if text != "" {
		t.Fatalf("期望文本为空，实际 %q", text)
	}
	if snap := rec.snapshot(); snap.hits != 0 {
		t.Fatalf("空音频应发请求前返回，期望 0 次调用，实际 %d", snap.hits)
	}
}

func TestWhisperTranscribeTimeout(t *testing.T) {
	srv := newTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(600 * time.Millisecond):
			_, _ = w.Write([]byte("{\"text\":\"late\"}"))
		}
	}))
	p := NewWhisperProvider(Config{Provider: "whisper", APIKey: "k", BaseURL: srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	text, err := p.Transcribe(ctx, []byte("audio"), "a.wav")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("期望 ctx 超时返回 error，实际 text=%q err=nil", text)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("期望 DeadlineExceeded，实际 %v", err)
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("期望及时返回 <1.5s，实际 %v", elapsed)
	}
}

func TestWhisperProviderName(t *testing.T) {
	if got := NewWhisperProvider(Config{}).Name(); got != "whisper" {
		t.Errorf("Provider 空期望 Name whisper（whisper.go:40-45），实际 %q", got)
	}
	if got := NewWhisperProvider(Config{Provider: "groq"}).Name(); got != "groq" {
		t.Errorf("期望 Name 原样回显 groq，实际 %q", got)
	}
}
