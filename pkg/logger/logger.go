package logger

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// LogLevel 日志级别
type LogLevel int

const (
	TraceLevel LogLevel = iota
	DebugLevel
	InfoLevel
	WarnLevel
	ErrorLevel
	CriticalLevel
)

// String 返回日志级别的字符串表示
func (l LogLevel) String() string {
	switch l {
	case TraceLevel:
		return "TRACE"
	case DebugLevel:
		return "DEBUG"
	case InfoLevel:
		return "INFO"
	case WarnLevel:
		return "WARN"
	case ErrorLevel:
		return "ERROR"
	case CriticalLevel:
		return "CRITICAL"
	default:
		return "UNKNOWN"
	}
}

// ParseLogLevel 从字符串解析日志级别
func ParseLogLevel(s string) LogLevel {
	switch strings.ToUpper(s) {
	case "TRACE":
		return TraceLevel
	case "DEBUG":
		return DebugLevel
	case "INFO":
		return InfoLevel
	case "WARN", "WARNING":
		return WarnLevel
	case "ERROR":
		return ErrorLevel
	case "CRITICAL", "FATAL":
		return CriticalLevel
	default:
		return InfoLevel
	}
}

// Logger 日志记录器
type Logger struct {
	mu           sync.RWMutex
	consoleLevel LogLevel
	fileLevel    LogLevel
	consoleOut   io.Writer
	fileOut      io.Writer
	tag          string
}

// Config 日志配置
type Config struct {
	ConsoleLevel string `toml:"console_level"`
	FileLevel    string `toml:"file_level"`
	LogFile      string `toml:"log_file"`
	Tag          string `toml:"tag"`
}

// New 创建新的日志记录器
func New(cfg Config) *Logger {
	logger := &Logger{
		consoleLevel: ParseLogLevel(cfg.ConsoleLevel),
		fileLevel:    ParseLogLevel(cfg.FileLevel),
		consoleOut:   os.Stdout,
		tag:          cfg.Tag,
	}

	// 如果配置了日志文件，创建文件输出
	if cfg.LogFile != "" {
		// 确保目录存在
		dir := filepath.Dir(cfg.LogFile)
		if err := os.MkdirAll(dir, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "创建日志目录失败：%v\n", err)
		} else {
			file, err := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
			if err != nil {
				fmt.Fprintf(os.Stderr, "打开日志文件失败：%v\n", err)
			} else {
				logger.fileOut = file
			}
		}
	}

	return logger
}

// SetConsoleLevel 设置控制台日志级别
func (l *Logger) SetConsoleLevel(level LogLevel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.consoleLevel = level
}

// SetFileLevel 设置文件日志级别
func (l *Logger) SetFileLevel(level LogLevel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fileLevel = level
}

// formatMessage 格式化日志消息
// 格式：[2026.04.01 09:16] [TAG] INFO    | file.go:123: test message
func (l *Logger) formatMessage(level LogLevel, tag string, message string, file string, line int) string {
	// 时间戳 [2026-04-19 11:17:46]
	timestamp := time.Now().Format("2006-01-02 15:04:05")

	// 主标签 [WG-QUICK-WIN] 或自定义 tag
	mainTag := l.tag
	if mainTag == "" {
		mainTag = "MAIN"
	}

	// 使用传入的 tag（如模块名、goroutine 标识等）
	logTag := mainTag
	if tag != "" {
		logTag = tag
	}

	// 文件名和行号
	shortFile := filepath.Base(file)

	// 日志级别，左对齐填充 8 个字符
	levelStr := fmt.Sprintf("%-8s", level.String())

	// 组合消息
	return fmt.Sprintf("[%s] [%s] %s| %s:%d: %s",
		timestamp, logTag, levelStr, shortFile, line, message)
}

// findCaller 查找真正的调用者位置
// 跳过 logger.go 和内部包装函数，找到第一个不在 logger 包中的调用者
func findCaller() (string, int) {
	// 从第 2 层开始查找（跳过当前函数）
	for i := 2; i < 15; i++ {
		pc, file, line, ok := runtime.Caller(i)
		if !ok {
			break
		}

		// 获取函数名
		fn := runtime.FuncForPC(pc)
		if fn == nil {
			continue
		}

		fnName := fn.Name()

		// 跳过 logger 包内部的函数
		if strings.Contains(fnName, "/logger.") || strings.HasSuffix(fnName, ".logger") {
			continue
		}

		// 跳过 logger.go 文件
		if strings.HasSuffix(file, "logger.go") {
			continue
		}

		return file, line
	}

	// 如果找不到，返回未知
	return "unknown", 0
}

// log 内部日志方法
func (l *Logger) log(level LogLevel, tag string, msg string) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	// 获取调用者信息
	file, line := findCaller()

	formattedMsg := l.formatMessage(level, tag, msg, file, line)

	// 输出到控制台
	if level >= l.consoleLevel {
		fmt.Fprintln(l.consoleOut, formattedMsg)
	}

	// 输出到文件
	if l.fileOut != nil && level >= l.fileLevel {
		fmt.Fprintln(l.fileOut, formattedMsg)
	}
}

// Trace 记录 TRACE 级别日志
func (l *Logger) Trace(msg string) {
	l.log(TraceLevel, "", msg)
}

// Tracef 记录 TRACE 级别日志（格式化）
func (l *Logger) Tracef(format string, args ...interface{}) {
	l.log(TraceLevel, "", fmt.Sprintf(format, args...))
}

// Debug 记录 DEBUG 级别日志
func (l *Logger) Debug(msg string) {
	l.log(DebugLevel, "", msg)
}

// Debugf 记录 DEBUG 级别日志（格式化）
func (l *Logger) Debugf(format string, args ...interface{}) {
	l.log(DebugLevel, "", fmt.Sprintf(format, args...))
}

// Info 记录 INFO 级别日志
func (l *Logger) Info(msg string) {
	l.log(InfoLevel, "", msg)
}

// Infof 记录 INFO 级别日志（格式化）
func (l *Logger) Infof(format string, args ...interface{}) {
	l.log(InfoLevel, "", fmt.Sprintf(format, args...))
}

// Warn 记录 WARN 级别日志
func (l *Logger) Warn(msg string) {
	l.log(WarnLevel, "", msg)
}

// Warnf 记录 WARN 级别日志（格式化）
func (l *Logger) Warnf(format string, args ...interface{}) {
	l.log(WarnLevel, "", fmt.Sprintf(format, args...))
}

// Error 记录 ERROR 级别日志
func (l *Logger) Error(msg string) {
	l.log(ErrorLevel, "", msg)
}

// Errorf 记录 ERROR 级别日志（格式化）
func (l *Logger) Errorf(format string, args ...interface{}) {
	l.log(ErrorLevel, "", fmt.Sprintf(format, args...))
}

// Critical 记录 CRITICAL 级别日志
func (l *Logger) Critical(msg string) {
	l.log(CriticalLevel, "", msg)
}

// Criticalf 记录 CRITICAL 级别日志（格式化）
func (l *Logger) Criticalf(format string, args ...interface{}) {
	l.log(CriticalLevel, "", fmt.Sprintf(format, args...))
}

// WithTag 创建带标签的日志记录器
// tag 可用于标识模块名、goroutine_id 等
func (l *Logger) WithTag(tag string) *Logger {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return &Logger{
		consoleLevel: l.consoleLevel,
		fileLevel:    l.fileLevel,
		consoleOut:   l.consoleOut,
		fileOut:      l.fileOut,
		tag:          tag,
	}
}

// Close 关闭日志记录器
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if f, ok := l.fileOut.(*os.File); ok {
		return f.Close()
	}
	return nil
}

// DefaultLogger 默认日志记录器
var DefaultLogger = New(Config{
	ConsoleLevel: "INFO",
	FileLevel:    "DEBUG",
	Tag:          "WG-QUICK-WIN",
})

// Trace 记录 TRACE 级别日志
func Trace(msg string) {
	DefaultLogger.Trace(msg)
}

// Tracef 记录 TRACE 级别日志（格式化）
func Tracef(format string, args ...interface{}) {
	DefaultLogger.Tracef(format, args...)
}

// Debug 记录 DEBUG 级别日志
func Debug(msg string) {
	DefaultLogger.Debug(msg)
}

// Debugf 记录 DEBUG 级别日志（格式化）
func Debugf(format string, args ...interface{}) {
	DefaultLogger.Debugf(format, args...)
}

// Info 记录 INFO 级别日志
func Info(msg string) {
	DefaultLogger.Info(msg)
}

// Infof 记录 INFO 级别日志（格式化）
func Infof(format string, args ...interface{}) {
	DefaultLogger.Infof(format, args...)
}

// Warn 记录 WARN 级别日志
func Warn(msg string) {
	DefaultLogger.Warn(msg)
}

// Warnf 记录 WARN 级别日志（格式化）
func Warnf(format string, args ...interface{}) {
	DefaultLogger.Warnf(format, args...)
}

// Error 记录 ERROR 级别日志
func Error(msg string) {
	DefaultLogger.Error(msg)
}

// Errorf 记录 ERROR 级别日志（格式化）
func Errorf(format string, args ...interface{}) {
	DefaultLogger.Errorf(format, args...)
}

// Critical 记录 CRITICAL 级别日志
func Critical(msg string) {
	DefaultLogger.Critical(msg)
}

// Criticalf 记录 CRITICAL 级别日志（格式化）
func Criticalf(format string, args ...interface{}) {
	DefaultLogger.Criticalf(format, args...)
}

// WithTag 创建带标签的日志记录器
func WithTag(tag string) *Logger {
	return DefaultLogger.WithTag(tag)
}
