package tracing

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	sls "github.com/aliyun/aliyun-log-go-sdk"
	"github.com/gogo/protobuf/proto"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// slsExporter 把 OTel span 转成 SLS service-trace-traces logstore 里的记录。
// 字段与阿里云可观测应用既有 Zipkin/UEM span 保持一致，便于同一张表检索。
type slsExporter struct {
	client   sls.ClientInterface
	project  string
	logstore string
	host     string
}

func newSLSExporter(endpoint, ak, sk, region, project, logstore string) (*slsExporter, error) {
	client := sls.CreateNormalInterface(endpoint, ak, sk, "")
	if region != "" {
		client.SetRegion(region)
	}
	host, _ := os.Hostname()
	return &slsExporter{
		client:   client,
		project:  project,
		logstore: logstore,
		host:     host,
	}, nil
}

func (e *slsExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	if len(spans) == 0 {
		return nil
	}
	lg := &sls.LogGroup{Logs: make([]*sls.Log, 0, len(spans)), Source: proto.String(e.host)}
	for _, s := range spans {
		lg.Logs = append(lg.Logs, spanToSLSLog(s, e.host))
	}
	return e.client.PutLogs(e.project, e.logstore, lg)
}

func (e *slsExporter) Shutdown(_ context.Context) error {
	return nil
}

// spanToSLSLog 按 SLS trace logstore 既有 schema 逐字段映射。
func spanToSLSLog(s sdktrace.ReadOnlySpan, host string) *sls.Log {
	sc := s.SpanContext()
	kv := map[string]string{
		"error_source":  "backend",
		"traceID":       sc.TraceID().String(),
		"spanID":        sc.SpanID().String(),
		"name":          s.Name(),
		"service":       serviceName(s.Resource()),
		"kind":          s.SpanKind().String(),
		"start":         fmt.Sprint(s.StartTime().UnixMicro()),
		"end":           fmt.Sprint(s.EndTime().UnixMicro()),
		"duration":      fmt.Sprint(s.EndTime().Sub(s.StartTime()).Microseconds()),
		"statusCode":    strings.ToUpper(s.Status().Code.String()),
		"statusMessage": s.Status().Description,
		"traceState":    sc.TraceState().String(),
		"resource":      attrsJSON(s.Resource().Attributes()),
		"attribute":     attrsJSON(s.Attributes()),
		"logs":          eventsJSON(s.Events()),
		"links":         linksJSON(s.Links()),
		"host":          host,
		"otlp.name":     "",
		"otlp.version":  "",
	}
	// 根 span 也必须带 parentSpanID="" 键：SLS 控制台 trace 详情页构建调用树时依赖该字段存在，缺失会报 can not find trace
	kv["parentSpanID"] = ""
	if parent := s.Parent(); parent.IsValid() {
		kv["parentSpanID"] = parent.SpanID().String()
	}
	return &sls.Log{
		Time:     proto.Uint32(uint32(s.EndTime().Unix())),
		TimeNs:   proto.Uint32(uint32(s.EndTime().Nanosecond())),
		Contents: logContents(kv),
	}
}

func serviceName(r interface{ Attributes() []attribute.KeyValue }) string {
	for _, a := range r.Attributes() {
		if a.Key == "service.name" {
			return a.Value.AsString()
		}
	}
	return ""
}

func logContents(kv map[string]string) []*sls.LogContent {
	out := make([]*sls.LogContent, 0, len(kv))
	for k, v := range kv {
		out = append(out, &sls.LogContent{Key: proto.String(k), Value: proto.String(v)})
	}
	return out
}

// attrsJSON 把所有值转成字符串，与 SLS 既有 span 一致（原生 span 的 attribute 全为字符串值）。
// 控制台 trace 详情解析器假定属性值为字符串，遇到 JSON 数字会报 InternalError。
func attrsJSON(attrs []attribute.KeyValue) string {
	m := make(map[string]string, len(attrs))
	for _, a := range attrs {
		m[string(a.Key)] = fmt.Sprint(a.Value.AsInterface())
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func eventsJSON(events []sdktrace.Event) string {
	// 与 SLS 既有 span 的 logs 字段一致：time 为纳秒数字，键名为 attribute。
	type ev struct {
		Name       string            `json:"name"`
		Time       int64             `json:"time"`
		Attributes map[string]string `json:"attribute"`
	}
	out := make([]ev, 0, len(events))
	for _, e := range events {
		m := make(map[string]string, len(e.Attributes))
		for _, a := range e.Attributes {
			m[string(a.Key)] = fmt.Sprint(a.Value.AsInterface())
		}
		out = append(out, ev{
			Name:       e.Name,
			Time:       e.Time.UnixNano(),
			Attributes: m,
		})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func linksJSON(links []sdktrace.Link) string {
	type lk struct {
		TraceID string `json:"traceID"`
		SpanID  string `json:"spanID"`
	}
	out := make([]lk, 0, len(links))
	for _, l := range links {
		out = append(out, lk{
			TraceID: l.SpanContext.TraceID().String(),
			SpanID:  l.SpanContext.SpanID().String(),
		})
	}
	b, _ := json.Marshal(out)
	return string(b)
}
