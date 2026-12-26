package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dushixiang/uart_sms_forwarder/config"
	"github.com/valyala/fasttemplate"
	"go.uber.org/zap"
	"gopkg.in/gomail.v2"
)

type cachedWeComToken struct {
	token     string
	expiresAt time.Time
}

// Notifier 告警通知服务
type Notifier struct {
	logger           *zap.Logger
	httpClient       *http.Client
	weComAPIBaseURL  string
	disableSSRFCheck bool

	tokenMu    sync.Mutex
	weComToken map[string]cachedWeComToken
}

func NewNotifier(logger *zap.Logger) *Notifier {
	return &Notifier{
		logger:          logger,
		httpClient:      newSafeHTTPClient(10 * time.Second),
		weComAPIBaseURL: "https://qyapi.weixin.qq.com",
		weComToken:      make(map[string]cachedWeComToken),
	}
}

func (n *Notifier) requestClient() *http.Client {
	if n.httpClient != nil {
		return n.httpClient
	}
	return newSafeHTTPClient(10 * time.Second)
}

func notificationLocation() *time.Location {
	tz := strings.TrimSpace(os.Getenv("TZ"))
	if tz == "" {
		return time.Local
	}

	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}

	switch tz {
	case "Asia/Shanghai", "CST-8":
		return time.FixedZone("Asia/Shanghai", 8*60*60)
	default:
		return time.Local
	}
}

func formatNotificationTime(timestamp int64) string {
	return time.Unix(timestamp, 0).In(notificationLocation()).Format(time.DateTime)
}

// NotificationMessage 通用通知消息（支持短信、来电等）
type NotificationMessage struct {
	Type       string // "sms" 或 "call"
	DeviceName string
	From       string
	Content    string // 短信内容（来电时为空）
	Timestamp  int64
}

func (m NotificationMessage) String() string {
	timestamp := formatNotificationTime(m.Timestamp)
	deviceLine := ""
	if strings.TrimSpace(m.DeviceName) != "" {
		deviceLine = fmt.Sprintf("设备: %s\n", m.DeviceName)
	}
	switch m.Type {
	case "call":
		return fmt.Sprintf(`来电通知
----
%s来电号码: %s
时间: %s
`,
			deviceLine,
			m.From,
			timestamp,
		)
	default: // "sms"
		return fmt.Sprintf(`%s
----
%s
来自: %s
时间: %s
`,
			m.Content,
			deviceLine,
			m.From,
			timestamp,
		)
	}
}

// sendDingTalk 发送钉钉通知
func (n *Notifier) sendDingTalk(ctx context.Context, webhook, secret, message string) error {
	// 构造钉钉消息体
	body := map[string]interface{}{
		"msgtype": "text",
		"text": map[string]string{
			"content": message,
		},
	}

	// 如果有加签密钥，计算签名（Base64 结果必须 URL 转义，否则 +/= 会破坏签名）
	timestamp := time.Now().UnixMilli()
	if secret != "" {
		sign := n.calculateDingTalkSign(timestamp, secret)
		webhook = fmt.Sprintf("%s&timestamp=%d&sign=%s", webhook, timestamp, url.QueryEscape(sign))
	}
	respBody, err := n.sendJSONRequest(ctx, webhook, body)
	if err != nil {
		return err
	}
	var dtResp struct {
		Errcode int    `json:"errcode"`
		Errmsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(respBody, &dtResp); err == nil && dtResp.Errcode != 0 {
		return fmt.Errorf("钉钉返回错误(%d): %s", dtResp.Errcode, dtResp.Errmsg)
	}
	return nil
}

// calculateDingTalkSign 计算钉钉加签
func (n *Notifier) calculateDingTalkSign(timestamp int64, secret string) string {
	stringToSign := fmt.Sprintf("%d\n%s", timestamp, secret)
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

type WeComResult struct {
	Errcode   int    `json:"errcode"`
	Errmsg    string `json:"errmsg"`
	Type      string `json:"type"`
	MediaId   string `json:"media_id"`
	CreatedAt string `json:"created_at"`
}

// sendWeCom 发送企业微信通知
func (n *Notifier) sendWeCom(ctx context.Context, webhook, message string) error {
	body := map[string]interface{}{
		"msgtype": "text",
		"text": map[string]string{
			"content": message,
		},
	}
	result, err := n.sendJSONRequest(ctx, webhook, body)
	if err != nil {
		return err
	}
	var weComResult WeComResult
	if err := json.Unmarshal(result, &weComResult); err != nil {
		return err
	}
	if weComResult.Errcode != 0 {
		return fmt.Errorf("%s", weComResult.Errmsg)
	}
	return nil
}

type weComTokenResponse struct {
	WeComResult
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

// SendWeComWebhook delivers a text message to an Enterprise WeCom group robot.
// The full webhook stays in private runtime configuration and is never logged.
func (n *Notifier) SendWeComWebhook(ctx context.Context, webhook, message string) error {
	if strings.TrimSpace(webhook) == "" {
		return fmt.Errorf("企业微信群机器人 Webhook 未配置")
	}
	if err := n.sendWeCom(ctx, webhook, message); err != nil {
		return fmt.Errorf("企业微信群机器人通知发送失败")
	}
	return nil
}

// SendWeComApp delivers a text message through an Enterprise WeCom application.
func (n *Notifier) SendWeComApp(ctx context.Context, cfg config.WeComAppConfig, message string) error {
	if strings.TrimSpace(cfg.CorpID) == "" || strings.TrimSpace(cfg.Secret) == "" || cfg.AgentID == 0 {
		return fmt.Errorf("企业微信应用配置不完整")
	}

	baseURL := strings.TrimRight(n.weComAPIBaseURL, "/")
	accessToken, err := n.getWeComAccessToken(ctx, baseURL, cfg)
	if err != nil {
		return err
	}

	messageBody := map[string]interface{}{
		"agentid": cfg.AgentID,
		"msgtype": "text",
		"text":    map[string]string{"content": message},
		"safe":    0,
	}
	if strings.TrimSpace(cfg.ToUser) == "" || cfg.ToUser == "@all" {
		messageBody["toall"] = 1
	} else {
		messageBody["touser"] = cfg.ToUser
	}

	result, err := n.sendJSONRequest(ctx, baseURL+"/cgi-bin/message/send?access_token="+url.QueryEscape(accessToken), messageBody)
	if err != nil {
		return fmt.Errorf("企业微信应用消息发送失败: %w", err)
	}
	var sendResult WeComResult
	if err := json.Unmarshal(result, &sendResult); err != nil {
		return fmt.Errorf("解析企业微信应用消息响应失败")
	}
	if sendResult.Errcode != 0 {
		if sendResult.Errcode == 42001 || sendResult.Errcode == 40014 {
			n.invalidateWeComToken(baseURL, cfg)
		}
		return fmt.Errorf("企业微信应用消息发送失败: %s", sendResult.Errmsg)
	}
	return nil
}

func (n *Notifier) weComTokenCacheKey(baseURL string, cfg config.WeComAppConfig) string {
	return baseURL + "|" + cfg.CorpID + "|" + strconv.Itoa(cfg.AgentID)
}

func (n *Notifier) invalidateWeComToken(baseURL string, cfg config.WeComAppConfig) {
	n.tokenMu.Lock()
	delete(n.weComToken, n.weComTokenCacheKey(baseURL, cfg))
	n.tokenMu.Unlock()
}

func (n *Notifier) getWeComAccessToken(ctx context.Context, baseURL string, cfg config.WeComAppConfig) (string, error) {
	cacheKey := n.weComTokenCacheKey(baseURL, cfg)
	n.tokenMu.Lock()
	if n.weComToken != nil {
		if cached, ok := n.weComToken[cacheKey]; ok && time.Now().Before(cached.expiresAt) {
			n.tokenMu.Unlock()
			return cached.token, nil
		}
	}
	n.tokenMu.Unlock()

	query := url.Values{}
	query.Set("corpid", cfg.CorpID)
	query.Set("corpsecret", cfg.Secret)
	tokenURL := baseURL + "/cgi-bin/gettoken?" + query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL, nil)
	if err != nil {
		return "", fmt.Errorf("创建企业微信应用令牌请求失败")
	}
	resp, err := n.requestClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("企业微信应用令牌请求失败")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", fmt.Errorf("读取企业微信应用令牌响应失败")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("企业微信应用令牌请求失败，状态码: %d", resp.StatusCode)
	}

	var token weComTokenResponse
	if err := json.Unmarshal(body, &token); err != nil {
		return "", fmt.Errorf("解析企业微信应用令牌响应失败")
	}
	if token.Errcode != 0 || token.AccessToken == "" {
		return "", fmt.Errorf("企业微信应用获取令牌失败: %s", token.Errmsg)
	}

	ttl := time.Duration(token.ExpiresIn-60) * time.Second
	if ttl > 0 {
		n.tokenMu.Lock()
		if n.weComToken == nil {
			n.weComToken = make(map[string]cachedWeComToken)
		}
		n.weComToken[cacheKey] = cachedWeComToken{
			token:     token.AccessToken,
			expiresAt: time.Now().Add(ttl),
		}
		n.tokenMu.Unlock()
	}
	return token.AccessToken, nil
}

// sendFeishu 发送飞书通知
func (n *Notifier) sendFeishu(ctx context.Context, webhook, signSecret, message string) error {
	body := map[string]interface{}{
		"msg_type": "text",
		"content": map[string]string{
			"text": message,
		},
	}

	// 如果有加签密钥，计算签名
	if signSecret != "" {
		timestamp := time.Now().Unix()
		stringToSign := fmt.Sprintf("%v", timestamp) + "\n" + signSecret
		var data []byte
		h := hmac.New(sha256.New, []byte(stringToSign))
		_, err := h.Write(data)
		if err != nil {
			return err
		}
		signature := base64.StdEncoding.EncodeToString(h.Sum(nil))

		// 将签名和时间戳加入请求头
		body["timestamp"] = fmt.Sprintf("%v", timestamp)
		body["sign"] = signature
	}

	respBody, err := n.sendJSONRequest(ctx, webhook, body)
	if err != nil {
		return err
	}
	var fsResp struct {
		Code       int    `json:"code"`
		StatusCode int    `json:"StatusCode"`
		Msg        string `json:"msg"`
	}
	if err := json.Unmarshal(respBody, &fsResp); err == nil {
		if fsResp.Code != 0 || fsResp.StatusCode != 0 {
			return fmt.Errorf("飞书返回错误(%d/%d): %s", fsResp.Code, fsResp.StatusCode, fsResp.Msg)
		}
	}
	return nil
}

// 导出方法
func (n *Notifier) SendTelegramByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	return n.sendTelegramByConfig(ctx, config, message)
}

func (n *Notifier) sendTelegramByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	apitoken, ok := config["apiToken"].(string)
	if !ok || strings.TrimSpace(apitoken) == "" {
		return fmt.Errorf("Telegram 配置缺少 apiToken")
	}
	userid, ok := config["userid"].(string)
	if !ok || strings.TrimSpace(userid) == "" {
		return fmt.Errorf("Telegram 配置缺少 userid")
	}
	proxyEnabled, _ := config["proxyEnabled"].(bool)
	proxyUrl, _ := config["proxyUrl"].(string)
	proxyUsername, _ := config["proxyUsername"].(string)
	proxyPassword, _ := config["proxyPassword"].(string)

	// 构建发送消息的URL
	baseURL := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", apitoken)
	body := map[string]interface{}{
		"chat_id": userid,
		"text":    message,
		//"parse_mode": "markdown",
	}

	if proxyEnabled {
		proxyFullUrl, err := buildProxyURL(proxyUrl, proxyUsername, proxyPassword)
		if err != nil {
			n.logger.Error("代理配置错误", zap.Error(err))
			return err
		}
		_, err = n.sendJSONRequestWithProxy(ctx, baseURL, proxyFullUrl, body)
		if err != nil {
			return err
		}
	} else {
		_, err := n.sendJSONRequest(ctx, baseURL, body)
		if err != nil {
			return err
		}
	}
	return nil
}

// sendCustomWebhook 发送自定义Webhook
func (n *Notifier) sendCustomWebhook(ctx context.Context, config map[string]interface{}, msg NotificationMessage) error {
	// 解析配置
	webhookURL, ok := config["url"].(string)
	if !ok || webhookURL == "" {
		return fmt.Errorf("自定义Webhook配置缺少 url")
	}
	if !n.disableSSRFCheck {
		if _, err := validateExternalURL(webhookURL); err != nil {
			return fmt.Errorf("自定义Webhook目标被拒绝: %w", err)
		}
	}

	// 获取请求方法，默认 POST
	method := "POST"
	if m, ok := config["method"].(string); ok && m != "" {
		method = strings.ToUpper(m)
	}

	// 获取自定义请求头
	headers := make(map[string]string)
	if h, ok := config["headers"].(map[string]interface{}); ok {
		for k, v := range h {
			if strVal, ok := v.(string); ok {
				headers[k] = strVal
			}
		}
	}

	customBody, ok := config["body"].(string)
	if !ok || customBody == "" {
		return fmt.Errorf("自定义Webhook配置缺少 body")
	}

	// 使用 fasttemplate 进行变量替换
	t := fasttemplate.New(customBody, "{{", "}}")
	escape := func(s string) string {
		b, _ := json.Marshal(s)
		// json.Marshal 会返回带双引号的字符串，例如 "hello\nworld"
		// 模板中不需要外层双引号，所以去掉
		return string(b[1 : len(b)-1])
	}

	bodyStr := t.ExecuteFuncString(func(w io.Writer, tag string) (int, error) {
		var v string

		switch tag {
		case "from":
			v = msg.From
		case "content":
			v = msg.Content
		case "type":
			v = msg.Type
		case "timestamp":
			v = formatNotificationTime(msg.Timestamp)
		default:
			return w.Write([]byte("{{" + tag + "}}"))
		}

		// 写入 JSON 安全转义后的值
		return w.Write([]byte(escape(v)))
	})
	n.logger.Debug("自定义Webhook请求体已构造", zap.Int("body_bytes", len(bodyStr)))
	var reqBody = strings.NewReader(bodyStr)
	contentType, _ := config["contentType"].(string)
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/json"
	}

	// 创建请求
	req, err := http.NewRequestWithContext(ctx, method, webhookURL, reqBody)
	if err != nil {
		return fmt.Errorf("创建请求失败: %w", err)
	}

	// 设置 Content-Type
	req.Header.Set("Content-Type", contentType)

	// 设置自定义请求头
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	// 发送请求
	client := n.requestClient()

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("发送请求失败: %w", err)
	}
	defer resp.Body.Close()

	// 读取响应
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("请求失败，状态码: %d, 响应: %s", resp.StatusCode, truncateForLog(string(respBody), 200))
	}

	n.logger.Info("自定义Webhook发送成功",
		zap.String("host", notificationEndpointHost(webhookURL)),
		zap.String("method", method),
		zap.Int("status", resp.StatusCode),
	)

	return nil
}

// sendJSONRequest 发送JSON请求
func (n *Notifier) sendJSONRequest(ctx context.Context, url string, body interface{}) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("序列化请求体失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	client := n.requestClient()

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发送请求失败: %w", err)
	}
	defer resp.Body.Close()

	// 读取响应
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("请求失败，状态码: %d, 响应: %s", resp.StatusCode, truncateForLog(string(respBody), 200))
	}

	n.logger.Info("通知发送成功", zap.String("host", notificationEndpointHost(url)))
	return respBody, nil
}

func notificationEndpointHost(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return parsed.Host
}

func (n *Notifier) sendJSONRequestWithProxy(ctx context.Context, url string, proxyUrl *url.URL, body interface{}) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("序列化请求体失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	transport := &http.Transport{
		Proxy: http.ProxyURL(proxyUrl),
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("发送请求失败: %w", err)
	}
	defer resp.Body.Close()

	// 读取响应
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("请求失败，状态码: %d, 响应: %s", resp.StatusCode, truncateForLog(string(respBody), 200))
	}

	n.logger.Info("通知发送成功", zap.String("host", notificationEndpointHost(url)), zap.Int("status", resp.StatusCode))
	return respBody, nil
}

// sendDingTalkByConfig 根据配置发送钉钉通知
func (n *Notifier) sendDingTalkByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	secretKey, ok := config["secretKey"].(string)
	if !ok || secretKey == "" {
		return fmt.Errorf("钉钉配置缺少 secretKey")
	}

	// 构造 Webhook URL
	webhook := fmt.Sprintf("https://oapi.dingtalk.com/robot/send?access_token=%s", secretKey)

	// 检查是否有加签密钥
	signSecret, _ := config["signSecret"].(string)

	return n.sendDingTalk(ctx, webhook, signSecret, message)
}

// sendWeComByConfig 根据配置发送企业微信通知
func (n *Notifier) sendWeComByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	secretKey, ok := config["secretKey"].(string)
	if !ok || secretKey == "" {
		return fmt.Errorf("企业微信配置缺少 secretKey")
	}

	// 构造 Webhook URL
	webhook := fmt.Sprintf("https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=%s", secretKey)

	return n.sendWeCom(ctx, webhook, message)
}

// sendFeishuByConfig 根据配置发送飞书通知
func (n *Notifier) sendFeishuByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	secretKey, ok := config["secretKey"].(string)
	if !ok || secretKey == "" {
		return fmt.Errorf("飞书配置缺少 secretKey")
	}

	// 构造 Webhook URL
	webhook := fmt.Sprintf("https://open.feishu.cn/open-apis/bot/v2/hook/%s", secretKey)

	// 检查是否有加签密钥
	signSecret, _ := config["signSecret"].(string)

	return n.sendFeishu(ctx, webhook, signSecret, message)
}

// SendDingTalkByConfig 导出方法供外部调用
func (n *Notifier) SendDingTalkByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	return n.sendDingTalkByConfig(ctx, config, message)
}

// SendWeComByConfig 导出方法供外部调用
func (n *Notifier) SendWeComByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	return n.sendWeComByConfig(ctx, config, message)
}

// SendFeishuByConfig 导出方法供外部调用
func (n *Notifier) SendFeishuByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	return n.sendFeishuByConfig(ctx, config, message)
}

// SendWebhookByConfig 导出方法供外部调用
func (n *Notifier) SendWebhookByConfig(ctx context.Context, config map[string]interface{}, msg NotificationMessage) error {
	return n.sendCustomWebhook(ctx, config, msg)
}

// sendEmail 发送邮件通知
func (n *Notifier) sendEmail(ctx context.Context, config map[string]interface{}, msg NotificationMessage) error {
	// 解析配置
	smtpHost, ok := config["smtpHost"].(string)
	if !ok || smtpHost == "" {
		return fmt.Errorf("邮件配置缺少 smtpHost")
	}

	smtpPort := 587
	switch v := config["smtpPort"].(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			parsed, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("无效的 SMTP 端口: %s", v)
			}
			smtpPort = parsed
		}
	case float64:
		smtpPort = int(v)
	case int:
		smtpPort = v
	}

	username, ok := config["username"].(string)
	if !ok || username == "" {
		return fmt.Errorf("邮件配置缺少 username")
	}

	password, ok := config["password"].(string)
	if !ok || password == "" {
		return fmt.Errorf("邮件配置缺少 password")
	}

	from, ok := config["from"].(string)
	if !ok || from == "" {
		return fmt.Errorf("邮件配置缺少 from")
	}

	to, ok := config["to"].(string)
	if !ok || to == "" {
		return fmt.Errorf("邮件配置缺少 to")
	}

	subject, ok := config["subject"].(string)
	if !ok || subject == "" {
		if msg.Type == "call" {
			subject = "来电通知 - {{from}}"
		} else {
			subject = "收到新短信 - {{from}}"
		}
	}

	// 模板变量替换函数
	replaceVars := func(template string) string {
		t := fasttemplate.New(template, "{{", "}}")
		return t.ExecuteFuncString(func(w io.Writer, tag string) (int, error) {
			var v string
			switch tag {
			case "from":
				v = msg.From
			case "content":
				v = msg.Content
			case "type":
				v = msg.Type
			case "timestamp":
				v = formatNotificationTime(msg.Timestamp)
			default:
				return w.Write([]byte("{{" + tag + "}}"))
			}
			return w.Write([]byte(v))
		})
	}

	// 替换主题中的变量并去除换行符，防止邮件头注入
	subject = strings.ReplaceAll(strings.ReplaceAll(replaceVars(subject), "\r", " "), "\n", " ")

	// 构造邮件内容
	body := msg.String()

	// 分隔多个收件人
	toList := strings.Split(to, ",")
	for i, addr := range toList {
		toList[i] = strings.TrimSpace(addr)
	}

	// 使用 gomail 创建邮件
	m := gomail.NewMessage()
	m.SetHeader("From", from)
	m.SetHeader("To", toList...)
	m.SetHeader("Subject", subject)
	m.SetBody("text/plain", body)

	// 创建 SMTP 拨号器
	d := gomail.NewDialer(smtpHost, smtpPort, username, password)

	// 发送邮件
	if err := d.DialAndSend(m); err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}

	n.logger.Info("邮件发送成功",
		zap.String("smtp_host", smtpHost),
		zap.Int("recipients", len(toList)),
		zap.Int("subject_len", len(subject)),
	)

	return nil
}

// sendEmailByConfig 根据配置发送邮件通知（用于测试）
func (n *Notifier) sendEmailByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	// 构造一个临时的 NotificationMessage 对象用于测试
	msg := NotificationMessage{
		Type:      "sms",
		From:      "测试发送方",
		Content:   message,
		Timestamp: time.Now().Unix(),
	}
	return n.sendEmail(ctx, config, msg)
}

// SendEmailByConfig 导出方法供外部调用（用于测试）
func (n *Notifier) SendEmailByConfig(ctx context.Context, config map[string]interface{}, message string) error {
	return n.sendEmailByConfig(ctx, config, message)
}

// SendEmail 发送邮件通知（通用方法）
func (n *Notifier) SendEmail(ctx context.Context, config map[string]interface{}, msg NotificationMessage) error {
	return n.sendEmail(ctx, config, msg)
}

func buildProxyURL(rawProxyURL string, username string, password string) (*url.URL, error) {
	u, err := url.Parse(rawProxyURL)
	if err != nil {
		return nil, err
	}

	if username != "" {
		u.User = url.UserPassword(username, password)
	}
	return u, nil
}
