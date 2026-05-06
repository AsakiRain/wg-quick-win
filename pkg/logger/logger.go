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
	FatalLevel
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
	case FatalLevel:
		return "FATAL"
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
	case "FATAL", "CRITICAL":
		return FatalLevel
	default:
		return InfoLevel
	}
}

// logEntry 表示队列中的一个日志条目
type logEntry struct {
	level LogLevel
	tag   string // 条目创建时的 tag（来自 WithTag 或空）
	msg   string
	file  string
	line  int
}

// Logger 日志记录器（异步队列模式）
type Logger struct {
	mu           sync.RWMutex
	consoleLevel LogLevel
	fileLevel    LogLevel
	consoleOut   io.Writer
	fileOut      io.Writer
	tag          string

	logChan chan *logEntry
	quit    chan struct{}
	once    sync.Once
}

// Config 日志配置
type Config struct {
	ConsoleLevel string `toml:"console_level"`
	FileLevel    string `toml:"file_level"`
	LogFile      string `toml:"log_file"`
	Tag          string `toml:"tag"`
	Rotate       *int   `toml:"rotate"`        // 日志轮转保留文件数量，nil 表示使用默认值 5，0 表示关闭，正数表示保留数量
	MaxSize      int64  `toml:"max_size"`      // 单个日志文件最大字节数，默认 1MB
}

const (
	defaultMaxSize  = 1 * 1024 * 1024 // 1MB
	defaultMaxFiles = 5               // 默认保留 5 个备份文件
)

// New 创建新的日志记录器
func New(cfg Config) *Logger {
	// 设置默认值
	maxFiles := defaultMaxFiles // 默认开启，保留 5 个
	if cfg.Rotate != nil {
		maxFiles = *cfg.Rotate
	}
	if cfg.MaxSize <= 0 {
		cfg.MaxSize = defaultMaxSize
	}

	logger := &Logger{
		consoleLevel: ParseLogLevel(cfg.ConsoleLevel),
		fileLevel:    ParseLogLevel(cfg.FileLevel),
		consoleOut:   os.Stdout,
		tag:          cfg.Tag,
		logChan:      make(chan *logEntry, 4096),
		quit:         make(chan struct{}),
	}

	// 如果配置了日志文件，创建文件输出
	if cfg.LogFile != "" {
		dir := filepath.Dir(cfg.LogFile)
		if err := os.MkdirAll(dir, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "创建日志目录失败：%v\n", err)
		} else {
			file, err := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
			if err != nil {
				fmt.Fprintf(os.Stderr, "打开日志文件失败：%v\n", err)
			} else {
				if maxFiles > 0 {
					logger.fileOut = newRotateWriter(file, cfg.LogFile, cfg.MaxSize, maxFiles)
				} else {
					logger.fileOut = file
				}
			}
		}
	}

	// 启动后台处理 goroutine
	go logger.processQueue()

	return logger
}

// processQueue 后台循环处理日志队列
func (l *Logger) processQueue() {
	for {
		select {
		case entry := <-l.logChan:
			l.writeEntry(entry)
		case <-l.quit:
			// 退出前清空队列
			for {
				select {
				case entry := <-l.logChan:
					l.writeEntry(entry)
				default:
					return
				}
			}
		}
	}
}

// writeEntry 实际执行写入操作（带文件错误处理）
func (l *Logger) writeEntry(entry *logEntry) {
	l.mu.RLock()
	// 使用 entry 中携带的 tag（来自 log() 方法中设置的 logger.tag）
	effectiveTag := entry.tag
	if effectiveTag == "" {
		effectiveTag = l.tag
	}
	l.mu.RUnlock()

	formattedMsg := l.formatMessage(entry.level, effectiveTag, entry.msg, entry.file, entry.line)

	// 输出到控制台
	if entry.level >= l.consoleLevel {
		fmt.Fprintln(l.consoleOut, formattedMsg)
	}

	// 输出到文件（带错误处理和 fallback）
	if l.fileOut != nil && entry.level >= l.fileLevel {
		if _, err := fmt.Fprintln(l.fileOut, formattedMsg); err != nil {
			// 文件写入失败，fallback 到 stderr
			fmt.Fprintf(os.Stderr, "日志文件写入失败，回退到 stderr: %v\n", err)
			fmt.Fprintln(os.Stderr, formattedMsg)

			// 如果文件句柄是 *os.File，尝试重新打开（处理临时权限/空间问题）
			if f, ok := l.fileOut.(*os.File); ok {
				// 关闭旧句柄
				f.Close()
				// 不再重试打开，避免无限循环，后续日志仅输出到 stderr
				l.mu.RUnlock()
				l.mu.Lock()
				l.fileOut = nil
				l.mu.Unlock()
				l.mu.RLock()
			}
		}
	}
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
// 格式：[2026-04-19 11:17:46] [TAG] FATAL  | file.go:123: test message
func (l *Logger) formatMessage(level LogLevel, tag string, message string, file string, line int) string {
	timestamp := time.Now().Format("2006-01-02 15:04:05")

	mainTag := l.tag
	if mainTag == "" {
		mainTag = "MAIN"
	}

	logTag := mainTag
	if tag != "" {
		logTag = tag
	}

	shortFile := filepath.Base(file)

	// 日志级别，左对齐填充 6 个字符（FATAL 5字符，TRACE 5字符）
	levelStr := fmt.Sprintf("%-6s", level.String())

	return fmt.Sprintf("[%s] [%s] %s| %s:%d: %s",
		timestamp, logTag, levelStr, shortFile, line, message)
}

// findCaller 查找真正的调用者位置
func findCaller() (string, int) {
	for i := 2; i < 15; i++ {
		pc, file, line, ok := runtime.Caller(i)
		if !ok {
			break
		}

		fn := runtime.FuncForPC(pc)
		if fn == nil {
			continue
		}

		fnName := fn.Name()

		if strings.Contains(fnName, "/logger.") || strings.HasSuffix(fnName, ".logger") {
			continue
		}

		if strings.HasSuffix(file, "logger.go") {
			continue
		}

		return file, line
	}

	return "unknown", 0
}

// log 内部日志方法（推入异步队列）
func (l *Logger) log(level LogLevel, tag string, msg string) {
	file, line := findCaller()

	// 如果 tag 为空，使用当前 logger 的 tag（支持 WithTag 子 logger）
	if tag == "" {
		l.mu.RLock()
		tag = l.tag
		l.mu.RUnlock()
	}

	entry := &logEntry{
		level: level,
		tag:   tag,
		msg:   msg,
		file:  file,
		line:  line,
	}

	select {
	case l.logChan <- entry:
		// 成功入队
	default:
		// 队列满，降级为同步输出到 stderr，防止日志丢失
		fmt.Fprintf(os.Stderr, "日志队列已满，降级同步输出: %s\n", msg)
	}
}

// Flush 刷新日志队列（等待所有待处理日志写入完成）
// 主要用于测试和优雅关闭
func (l *Logger) Flush() {
	// 发送一个哨兵条目并等待其处理完成
	done := make(chan struct{})
	l.logChan <- &logEntry{
		level: TraceLevel,
		tag:   "__FLUSH__",
		msg:   "",
		file:  "",
		line:  0,
	}
	// 由于是阻塞写入，当这个条目被 processQueue 处理时，队列已空
	// 但为了更可靠，我们短暂等待
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(done)
	}()
	<-done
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

// Fatal 记录 FATAL 级别日志
func (l *Logger) Fatal(msg string) {
	l.log(FatalLevel, "", msg)
}

// Fatalf 记录 FATAL 级别日志（格式化）
func (l *Logger) Fatalf(format string, args ...interface{}) {
	l.log(FatalLevel, "", fmt.Sprintf(format, args...))
}

// WithTag 创建带标签的日志记录器
func (l *Logger) WithTag(tag string) *Logger {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return &Logger{
		consoleLevel: l.consoleLevel,
		fileLevel:    l.fileLevel,
		consoleOut:   l.consoleOut,
		fileOut:      l.fileOut,
		tag:          tag,
		logChan:      l.logChan, // 共享同一个队列
		quit:         l.quit,
	}
}

// Close 关闭日志记录器
func (l *Logger) Close() error {
	l.once.Do(func() {
		close(l.quit)
	})

	l.mu.Lock()
	defer l.mu.Unlock()

	switch w := l.fileOut.(type) {
	case *os.File:
		if w != nil {
			return w.Close()
		}
	case *rotateWriter:
		return w.Close()
	}
	return nil
}

// DefaultLogger 默认日志记录器
var DefaultLogger = New(Config{
	ConsoleLevel: "INFO",
	FileLevel:    "DEBUG",
	Tag:          "wg-quick-win",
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

// Fatal 记录 FATAL 级别日志
func Fatal(msg string) {
	DefaultLogger.Fatal(msg)
}

// Fatalf 记录 FATAL 级别日志（格式化）
func Fatalf(format string, args ...interface{}) {
	DefaultLogger.Fatalf(format, args...)
}

// WithTag 创建带标签的日志记录器
func WithTag(tag string) *Logger {
	return DefaultLogger.WithTag(tag)
}

// rotateWriter 包装 io.WriteCloser，实现基于大小的日志轮转
type rotateWriter struct {
	mu          sync.Mutex
	file        *os.File
	path        string
	maxSize     int64
	currentSize int64
	maxFiles    int // 保留的备份文件数量
}

// newRotateWriter 创建新的 rotateWriter
func newRotateWriter(file *os.File, path string, maxSize int64, maxFiles int) *rotateWriter {
	rw := &rotateWriter{
		file:     file,
		path:     path,
		maxSize:  maxSize,
		maxFiles: maxFiles,
	}
	// 获取当前文件大小
	if info, err := file.Stat(); err == nil {
		rw.currentSize = info.Size()
	}
	return rw
}

// Write 写入数据，检查是否需要轮转
func (rw *rotateWriter) Write(p []byte) (n int, err error) {
	rw.mu.Lock()
	defer rw.mu.Unlock()

	// 检查是否需要轮转
	if rw.currentSize+int64(len(p)) > rw.maxSize {
		if err := rw.rotate(); err != nil {
			return 0, err
		}
	}

	n, err = rw.file.Write(p)
	rw.currentSize += int64(n)
	return n, err
}

// Close 关闭底层文件
func (rw *rotateWriter) Close() error {
	rw.mu.Lock()
	defer rw.mu.Unlock()
	if rw.file != nil {
		return rw.file.Close()
	}
	return nil
}

// rotate 执行日志轮转：将当前文件重命名为 .1，创建新文件
func (rw *rotateWriter) rotate() error {
	if rw.file != nil {
		rw.file.Close()
	}

	// 删除最老的备份文件（如果超过保留数量）
	for i := rw.maxFiles; i >= 1; i-- {
		oldPath := fmt.Sprintf("%s.%d", rw.path, i)
		if _, err := os.Stat(oldPath); err == nil {
			if i >= rw.maxFiles {
				os.Remove(oldPath) // 删除超出保留数量的文件
			} else {
				// 重命名 .N -> .N+1
				newPath := fmt.Sprintf("%s.%d", rw.path, i+1)
				os.Rename(oldPath, newPath)
			}
		}
	}

	// 重命名当前文件为 .1
	rotatedPath := rw.path + ".1"
	if err := os.Rename(rw.path, rotatedPath); err != nil {
		return fmt.Errorf("轮转日志文件失败: %w", err)
	}

	// 创建新文件
	newFile, err := os.OpenFile(rw.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("创建新日志文件失败: %w", err)
	}

	rw.file = newFile
	rw.currentSize = 0
	return nil
}
