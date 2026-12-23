package tracing

import (
	"errors"
	"os"
	"strconv"
	"sync"
	"time"

	sls "github.com/aliyun/aliyun-log-go-sdk"
	"github.com/gogo/protobuf/proto"

	"github.com/53AI/53AIHub/config"
)

// ClientErrorAPI 前端错误事件里附带的接口信息（已由 controller 校验截断）。
type ClientErrorAPI struct {
	Method       string
	URLTemplate  string
	Status       int
	BizCode      string
	RequestID    string
	DurationMs   float64
	ResponseBody string
}

// ClientErrorLog 前端错误事件写入 SLS 前的结构化记录。
type ClientErrorLog struct {
	EventID        string
	Kind           string
	Level          string
	App            string
	Route          string
	PageURL        string
	OperatorUserID string
	OperatorUser   string
	OperatorNick   string
	OperatorEID    string
	OperatorRole   string
	AuthUserID     string
	AuthNickname   string
	AuthRole       string
	AuthEID        string
	Message        string
	Stack          string
	RepeatCount    int
	API            *ClientErrorAPI
	UserAgent      string
	AppVersion     string
	TimestampMs    int64
}

var (
	clientErrorMu     sync.Mutex
	clientErrorClient *slsExporter
)

// WriteClientErrorLogs 把前端错误事件写入与 trace 相同的 SLS project/logstore。
// 客户端按 config.AliyunSLS* 懒创建；与 TRACING_ENABLED 无关，采样关闭时前端错误仍要落库。
func WriteClientErrorLogs(events []ClientErrorLog) error {
	if len(events) == 0 {
		return nil
	}
	exporter, err := getClientErrorExporter()
	if err != nil {
		return err
	}
	logs := make([]*sls.Log, 0, len(events))
	for _, e := range events {
		logs = append(logs, clientErrorToSLSLog(e, exporter.host))
	}
	lg := &sls.LogGroup{Logs: logs, Source: proto.String(exporter.host)}
	return exporter.client.PutLogs(exporter.project, exporter.logstore, lg)
}

func getClientErrorExporter() (*slsExporter, error) {
	clientErrorMu.Lock()
	defer clientErrorMu.Unlock()
	if clientErrorClient != nil {
		return clientErrorClient, nil
	}
	ak, sk := config.AliyunSLSAccessKeyID, config.AliyunSLSAccessKeySecret
	if ak == "" || sk == "" {
		ak, sk = os.Getenv("ALIYUN_SLS_ACCESS_KEY_ID"), os.Getenv("ALIYUN_SLS_ACCESS_KEY_SECRET")
	}
	if ak == "" || sk == "" {
		return nil, errors.New("SLS 未配置 ALIYUN_SLS_ACCESS_KEY_ID/SECRET")
	}
	e, err := newSLSExporter(
		config.AliyunSLSEndpoint, ak, sk, config.AliyunSLSRegion,
		config.AliyunSLSProject, config.AliyunSLSLogstore,
	)
	if err != nil {
		return nil, err
	}
	clientErrorClient = e
	return e, nil
}

// clientErrorToSLSLog 一条前端事件转一条 SLS 日志：error_source=front 与后端 span 区分，
// 其余字段与 span 记录保持同一套 key，方便在同一个 logstore 里联合检索。
func clientErrorToSLSLog(e ClientErrorLog, host string) *sls.Log {
	ts := e.TimestampMs
	if ts <= 0 {
		ts = time.Now().UnixMilli()
	}
	t := time.UnixMilli(ts)
	micros := strconv.FormatInt(t.UnixMicro(), 10)
	kv := map[string]string{
		"error_source":       "front",
		"error_app":          e.App,
		"event_id":           e.EventID,
		"kind":               e.Kind,
		"level":              e.Level,
		"route":              e.Route,
		"page_url":           e.PageURL,
		"operator_user_id":   e.OperatorUserID,
		"operator_username":  e.OperatorUser,
		"operator_nickname":  e.OperatorNick,
		"operator_eid":       e.OperatorEID,
		"operator_role":      e.OperatorRole,
		"auth_user_id":       e.AuthUserID,
		"auth_nickname":      e.AuthNickname,
		"auth_role":          e.AuthRole,
		"auth_eid":           e.AuthEID,
		"message":            e.Message,
		"stack":              e.Stack,
		"repeat_count":       strconv.Itoa(e.RepeatCount),
		"user_agent":         e.UserAgent,
		"app_version":        e.AppVersion,
		"timestamp":          strconv.FormatInt(ts, 10),
		"host":               host,
		"service":            config.AliyunSLSServiceName,
		"name":               "client_error",
		"statusCode":         "ERROR",
		"statusMessage":      e.Kind,
		"start":              micros,
		"end":                micros,
		"duration":           "0",
		"traceID":            "",
		"spanID":             "",
		"parentSpanID":       "",
		"traceState":         "",
		"resource":           "{}",
		"attribute":          "{}",
		"logs":               "[]",
		"links":              "[]",
		"otlp.name":          "",
		"otlp.version":       "",
	}
	if e.API != nil {
		kv["api_method"] = e.API.Method
		kv["api_url"] = e.API.URLTemplate
		kv["api_status"] = strconv.Itoa(e.API.Status)
		kv["api_biz_code"] = e.API.BizCode
		kv["api_request_id"] = e.API.RequestID
		kv["api_duration_ms"] = strconv.FormatFloat(e.API.DurationMs, 'f', -1, 64)
		kv["api_response_body"] = e.API.ResponseBody
	}
	return &sls.Log{
		Time:     proto.Uint32(uint32(t.Unix())),
		TimeNs:   proto.Uint32(uint32(t.Nanosecond())),
		Contents: logContents(kv),
	}
}
