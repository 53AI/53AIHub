// Package tracing 提供 OTel 链路追踪初始化、Gin 入口中间件及日志关联工具。
//
// 关闭（TRACING_ENABLED=false，默认）时不注册 Provider、不挂中间件、不产生 span，
// SpanFromContext 返回的仍是 noop span，开销可忽略。
package tracing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	otelgin "go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
	oteltrace "go.opentelemetry.io/otel/trace"

	"gorm.io/gorm"

	"github.com/53AI/53AIHub/common/utils/env"
	"github.com/53AI/53AIHub/config"
)

// isNotFoundErr 判断是否为「未找到」类正常结果：Redis 缓存未命中、GORM 查无记录。
// 这类错误不该标记为 span Error，否则错误统计被污染、真实故障被淹没。
func isNotFoundErr(err error) bool {
	return errors.Is(err, redis.Nil) || errors.Is(err, gorm.ErrRecordNotFound)
}

// isBlockingPopCmd 判断是否为阻塞式队列命令（brpop/blpop/brpoplpush，含 pipeline）。
// 后台 worker 用它们在空队列上阻塞等待（超时 5s），是心跳而非真实调用：
// 建 span 会刷屏并污染慢请求排序，故不记录。
func isBlockingPopCmd(command string) bool {
	name := strings.ToLower(strings.TrimSpace(command))
	if i := strings.IndexByte(name, ' '); i >= 0 {
		name = name[:i] // 去掉 " pipeline" 等后缀
	}
	switch name {
	case "brpop", "blpop", "brpoplpush":
		return true
	}
	return false
}

// orphanSlowThreshold 是「孤立慢调用」的记录阈值：无活跃父 span 的调用默认是噪音，
// 只有耗时超过该阈值才作为独立 root span 记录并打 tracing.orphan_slow 标记。
// 通过 TRACING_ORPHAN_SLOW_MS 调整（默认 1000ms）。
var orphanSlowThreshold = func() time.Duration {
	ms := env.Int("TRACING_ORPHAN_SLOW_MS", 1000)
	return time.Duration(ms) * time.Millisecond
}()

// shouldRecordOrphan 判断一条无活跃父 span 的调用是否值得记录：
// 快速调用跳过（无请求上下文、无法溯源、纯刷屏），慢调用保留（排查后台卡点）。
func shouldRecordOrphan(cost time.Duration) bool {
	return cost >= orphanSlowThreshold
}

var enabled bool

// Setup 在 model.InitDB 之后、gin.New 之前调用一次。
// 返回 shutdown 函数，在优雅退出时调用以刷出剩余 span。
func Setup() func(context.Context) {
	if !config.TracingEnabled {
		return func(context.Context) {}
	}
	ak := config.AliyunSLSAccessKeyID
	sk := config.AliyunSLSAccessKeySecret
	if ak == "" || sk == "" {
		ak, sk = os.Getenv("ALIYUN_SLS_ACCESS_KEY_ID"), os.Getenv("ALIYUN_SLS_ACCESS_KEY_SECRET")
	}
	if ak == "" || sk == "" {
		_, _ = os.Stderr.WriteString("【链路追踪】TRACING_ENABLED=true 但未配置 ALIYUN_SLS_ACCESS_KEY_ID/SECRET，追踪未启用\n")
		return func(context.Context) {}
	}

	exporter, err := newSLSExporter(
		config.AliyunSLSEndpoint, ak, sk, config.AliyunSLSRegion,
		config.AliyunSLSProject, config.AliyunSLSLogstore,
	)
	if err != nil {
		_, _ = os.Stderr.WriteString("【链路追踪】SLS exporter 初始化失败：\n" + err.Error() + "\n")
		return func(context.Context) {}
	}

	res, err := resource.New(context.Background(),
		resource.WithAttributes(
			semconv.ServiceName(config.AliyunSLSServiceName),
			semconv.ServiceVersion("1.0.0"),
			attribute.String("telemetry.sdk.name", "otel-go"),
		),
	)
	if err != nil {
		_, _ = os.Stderr.WriteString("【链路追踪】resource 初始化失败：" + err.Error() + "\n")
		return func(context.Context) {}
	}

	rate := config.TracingSampleRate
	if rate <= 0 || rate > 1 {
		rate = 1.0
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(rate))),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	enabled = true
	return func(ctx context.Context) {
		_ = tp.Shutdown(ctx)
	}
}

// Middleware 在 router.SetRouter 中 Use(Recovery) 之前挂载，覆盖所有 HTTP 入口。
// request_id 由更外层 middleware.Logger 写入 header/gin key，这里从 header 取并设为 span attribute。
func Middleware() gin.HandlerFunc {
	if !enabled {
		return func(c *gin.Context) { c.Next() }
	}
	// OPTIONS 预检请求（含跨域探测）不产生业务价值，跳过以降开销、避免噪音
	return otelgin.Middleware(config.AliyunSLSServiceName, otelgin.WithFilter(func(r *http.Request) bool {
		return r.Method != http.MethodOptions
	}))
}

// ClampStatusWriter 把请求结束时 c.Writer.Status() 的无效值（如 -1）归一为 200，
// 避免最外层 otelgin 中间件把流式断流/自定义 recorder 的无效状态码误记为 span Error
// （otelgin 对 code<100 无条件记 "Invalid HTTP status code -1"）。
//
// 必须挂在 tracing.Middleware() 之后：otelgin 在最外层、读的是 c.Next() 返回后的 c.Writer，
// 故这里用 defer 在所有内层 handler 跑完、otelgin 读 status 之前包一层代理 writer。
// 只覆盖 Status()，其余方法委托底层，不改变真实响应写出。
func ClampStatusWriter() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() { c.Writer = &clampedStatusWriter{ResponseWriter: c.Writer} }()
		c.Next()
	}
}

type clampedStatusWriter struct {
	gin.ResponseWriter
}

func (w *clampedStatusWriter) Status() int {
	status := w.ResponseWriter.Status()
	if status < 100 || status >= 600 {
		return http.StatusOK
	}
	return status
}

// RecordRequestParams 把 API 入参（query / path / JSON body）以脱敏形式记入当前 span，
// 供「堆栈里卡在哪一步」之外还能看到「这次请求带了什么参数」。
//   - 敏感键（token/密钥/password 等）值统一替换为 [REDACTED]；
//   - messages/tools/files/input 等数组、对象只记长度，绝不写完整 prompt/正文（L2 红线）；
//   - 标量字符串截断到 256 字节。
//
// 关闭追踪时是空操作；非 JSON / 超大 body 不读取，零额外开销。
// 挂在 tracing.Middleware() 之后，确保能拿到活跃 span。
func RecordRequestParams() gin.HandlerFunc {
	if !enabled {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		span := oteltrace.SpanFromContext(c.Request.Context())
		if span.IsRecording() {
			attrs := make([]attribute.KeyValue, 0, 8)
			for key, values := range c.Request.URL.Query() {
				attrs = append(attrs, attribute.String("http.query."+sanitizeAttrKey(key), sanitizeParamValue(key, strings.Join(values, ","))))
			}
			for _, p := range c.Params {
				attrs = append(attrs, attribute.String("http.path."+sanitizeAttrKey(p.Key), sanitizeParamValue(p.Key, p.Value)))
			}
			if isJSONRequest(c) && c.Request.ContentLength > 0 && c.Request.ContentLength <= maxParamBodyBytes {
				if body, err := io.ReadAll(c.Request.Body); err == nil && len(body) > 0 {
					c.Request.Body = io.NopCloser(bytes.NewBuffer(body))
					var payload map[string]interface{}
					if json.Unmarshal(body, &payload) == nil {
						for key, value := range payload {
							attrs = append(attrs, attribute.String("http.body."+sanitizeAttrKey(key), summarizeParamValue(key, value)))
						}
					}
				}
			}
			if len(attrs) > 0 {
				span.SetAttributes(attrs...)
			}
		}
		c.Next()
	}
}

const maxParamBodyBytes = 8192

const redactedParamValue = "[REDACTED]"

// isSensitiveParamKey 与 logger.isSensitiveLogKey 同一套标记，避免敏感值进 span。
// 不能复用 logger 包的函数：logger 已 import tracing，反向 import 会成环。
func isSensitiveParamKey(key string) bool {
	normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "", " ", "").Replace(key))
	for _, marker := range []string{
		"authorization", "apikey", "token", "secret", "password", "passwd",
		"cookie", "credential", "privatekey", "accesskey", "secretkey",
	} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func isJSONRequest(c *gin.Context) bool {
	ct := c.ContentType()
	return ct == "application/json" || strings.HasSuffix(ct, "+json")
}

func sanitizeAttrKey(key string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '.', '-':
			return '_'
		default:
			return r
		}
	}, key)
}

func sanitizeParamValue(key, value string) string {
	if isSensitiveParamKey(key) || value == "" {
		return redactedParamValue
	}
	return truncateParam(value)
}

// summarizeParamValue 对数组/对象只记长度，对标量截断，敏感键直接脱敏。
func summarizeParamValue(key string, value interface{}) string {
	if isSensitiveParamKey(key) {
		return redactedParamValue
	}
	switch v := value.(type) {
	case []interface{}:
		return fmt.Sprintf("[array:%d]", len(v))
	case map[string]interface{}:
		return fmt.Sprintf("[object:%d]", len(v))
	case string:
		if v == "" {
			return redactedParamValue
		}
		return truncateParam(v)
	default:
		return truncateParam(fmt.Sprintf("%v", v))
	}
}

func truncateParam(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
	if len(s) > 256 {
		return s[:256] + "...(truncated)"
	}
	return s
}

// SetRequestID 把 request_id 记入当前 span，供 SLS 按 request_id 反查整条链。
func SetRequestID(ctx context.Context, requestID string) {
	if !enabled || requestID == "" {
		return
	}
	span := oteltrace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attribute.String("request_id", requestID))
	}
}

// RecordRedis 为一条 Redis 命令建子 span（命中/未命中/key 记入 attribute）。
func RecordRedis(ctx context.Context, start time.Time, command, key string, cost time.Duration, hit bool, err error) {
	if !enabled || command == "" || isBlockingPopCmd(command) {
		return
	}
	attrs := []attribute.KeyValue{
		attribute.String("db.system", "redis"),
		attribute.String("db.statement", command),
		attribute.Bool("db.cache_hit", hit),
	}
	if key != "" {
		attrs = append(attrs, attribute.String("db.redis.key", key))
	}
	spanned := err != nil && !isNotFoundErr(err) // 缓存未命中不是错误，不污染错误统计
	if spanned {
		attrs = append(attrs, attribute.String("error.type", err.Error()))
	}
	// 无活跃父 span 的调用默认跳过（孤立调用无法溯源、纯刷屏）；
	// 只有超过阈值的慢调用才作为独立 root 记录，并打标记便于单独筛选。
	orphan := !oteltrace.SpanFromContext(ctx).SpanContext().IsValid()
	if orphan && !shouldRecordOrphan(cost) {
		return
	}
	if orphan {
		attrs = append(attrs, attribute.Bool("tracing.orphan_slow", true))
	}
	// 必须用全局 Tracer：ctx 无活跃 span 时 SpanFromContext 返回 noop，其 TracerProvider 产出的 span 永不上报。
	// 全局 provider 已挂 SLS Exporter；ctx 仍传入 Start，有活跃 span 时保留父子关系，无则成为独立 root span。
	tracer := otel.Tracer("redis")
	_, span := tracer.Start(ctx, "redis."+command,
		oteltrace.WithTimestamp(start),
		oteltrace.WithAttributes(attrs...),
	)
	if spanned {
		span.SetStatus(codes.Error, err.Error())
	}
	span.End(oteltrace.WithTimestamp(start.Add(cost)))
}

// RecordSQL 在 GORM Trace 层为每条 SQL 建子 span，携带 db.statement/rows/caller。
// begin 是查询起始时间，用 WithTimestamp 保证 span 时长即真实查询耗时。
func RecordSQL(ctx context.Context, begin time.Time, sql string, rows int64, caller string, err error) {
	if !enabled {
		return
	}
	attrs := []attribute.KeyValue{
		attribute.String("db.system", "sql"),
		attribute.String("db.statement", sql),
		attribute.Int64("db.rows_affected", rows),
	}
	if caller != "" {
		attrs = append(attrs, attribute.String("db.caller", caller))
	}
	spanned := err != nil && !isNotFoundErr(err) // 查无记录不是错误，不污染错误统计
	if spanned {
		attrs = append(attrs, attribute.String("error.type", err.Error()))
	}
	cost := time.Since(begin)
	// 无活跃父 span 的调用默认跳过（孤立调用无法溯源、纯刷屏）；
	// 只有超过阈值的慢调用才作为独立 root 记录，并打标记便于单独筛选。
	orphan := !oteltrace.SpanFromContext(ctx).SpanContext().IsValid()
	if orphan && !shouldRecordOrphan(cost) {
		return
	}
	if orphan {
		attrs = append(attrs, attribute.Bool("tracing.orphan_slow", true))
	}
	// 同上：用全局 Tracer 避免无 ctx 的调用被 noop 静默丢弃。
	tracer := otel.Tracer("dbgormlogger")
	_, span := tracer.Start(ctx, "db.sql",
		oteltrace.WithTimestamp(begin),
		oteltrace.WithAttributes(attrs...),
	)
	if spanned {
		span.SetStatus(codes.Error, err.Error())
	}
	span.End(oteltrace.WithTimestamp(time.Now()))
}

// RecordError 把错误记入当前 span（状态置 Error），替代开启追踪时的本地 Errorf。
func RecordError(ctx context.Context, err error, attrs ...attribute.KeyValue) {
	if !enabled || err == nil {
		return
	}
	span := oteltrace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}

// StartSpan 开启一个业务 span，返回的 ctx 携带该 span，调用方须在业务结束时 span.End()。
// 追踪关闭时全局 Provider 是 noop，本函数返回不可导出的 span，调用开销可忽略。
func StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, oteltrace.Span) {
	return otel.Tracer("business").Start(ctx, name, oteltrace.WithAttributes(attrs...))
}

// SpanFromContext 返回当前 span（关闭时是 noop）。供需要手动埋点的代码使用。
func SpanFromContext(ctx context.Context) oteltrace.Span {
	return oteltrace.SpanFromContext(ctx)
}

// Enabled 供日志侧做零开销短路判断。
func Enabled() bool {
	return enabled
}

// SetEnabledForTest 供跨包测试开启/关闭追踪，生产代码禁止调用。
func SetEnabledForTest(v bool) {
	enabled = v
}
