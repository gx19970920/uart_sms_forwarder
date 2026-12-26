package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"go.uber.org/zap"
)

func TestSendWeComApp(t *testing.T) {
	requests := make(chan *http.Request, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Clone(r.Context())
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			if r.URL.Query().Get("corpid") != "corp-id" || r.URL.Query().Get("corpsecret") != "app-secret" {
				t.Fatalf("unexpected token query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte("{\"errcode\":0,\"errmsg\":\"ok\",\"access_token\":\"token-value\",\"expires_in\":7200}"))
		case "/cgi-bin/message/send":
			if r.URL.Query().Get("access_token") != "token-value" {
				t.Fatalf("unexpected access token")
			}
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["toall"] != float64(1) || body["agentid"] != float64(1000007) || body["msgtype"] != "text" {
				t.Fatalf("unexpected application message body: %#v", body)
			}
			_, _ = w.Write([]byte("{\"errcode\":0,\"errmsg\":\"ok\"}"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	notifier := &Notifier{
		logger:           zap.NewNop(),
		httpClient:       server.Client(),
		weComAPIBaseURL:  server.URL,
		disableSSRFCheck: true,
	}
	if err := notifier.SendWeComApp(context.Background(), config.WeComAppConfig{
		CorpID:  "corp-id",
		AgentID: 1000007,
		Secret:  "app-secret",
		ToUser:  "@all",
	}, "test alert"); err != nil {
		t.Fatalf("SendWeComApp() error = %v", err)
	}

	for i := 0; i < 2; i++ {
		<-requests
	}
}

func TestSendWeComWebhook(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		text, ok := body["text"].(map[string]interface{})
		if !ok || body["msgtype"] != "text" || text["content"] != "test alert" {
			t.Fatalf("unexpected group robot body: %#v", body)
		}
		_, _ = w.Write([]byte("{\"errcode\":0,\"errmsg\":\"ok\"}"))
	}))
	defer server.Close()

	notifier := &Notifier{logger: zap.NewNop(), httpClient: server.Client(), disableSSRFCheck: true}
	if err := notifier.SendWeComWebhook(context.Background(), server.URL, "test alert"); err != nil {
		t.Fatalf("SendWeComWebhook() error = %v", err)
	}
}
