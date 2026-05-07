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

// ============================================================================
// 类型定义
// ============================================================================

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

// logEntry 表示队列中的一个日志条目
type logEntry struct {
	level LogLevel
	tag   string // 条目创建时的 tag（来自 WithTag 或空）
	msg   string
	file  string
	line  int
	done  chan struct{} // 可选：消费者处理完后关闭此 channel，用于 Flush 同步等待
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
	done    chan struct{} // 信号：goroutine 已退出
	once    sync.Once
}

// Config 日志配置
type Config struct {
	ConsoleLevel string `toml:"console_level"`
	FileLevel    string `toml:"file_level"`
	LogFile      string `toml:"log_file"`
	Tag          string `toml:"tag"`
	Rotate       *int   `toml:"rotate"`   // 日志轮转保留文件数量，nil 表示使用默认值 5，0 表示关闭，正数表示保留数量
	MaxSize      int64  `toml:"max_size"` // 单个日志文件最大字节数，默认 1MB
}

// ============================================================================
// 常量
// ============================================================================

const (
	// 日志轮转默认值
	defaultMaxSize  int64 = 1 * 1024 * 1024 // 1MB
	defaultMaxFiles       = 5               // 默认保留 5 个备份文件

	// 内部标记
	flushTag = "__FLUSH__" // Flush 哨兵标记
)

// LoggerConfig 日志记录器配置参数（对外暴露，避免包命名冲突）
var LoggerConfig = struct {
	// ChanSize 日志队列默认容量
	ChanSize int

	// CallerSkipStart findCaller 起始跳过帧数
	CallerSkipStart int

	// CallerSkipLimit findCaller 最大搜索帧数
	CallerSkipLimit int

	// DefaultTag 默认日志 tag
	DefaultTag string

	// DirPerm 目录创建权限
	DirPerm os.FileMode

	// FilePerm 文件创建权限
	FilePerm os.FileMode

	// LevelWidth 日志级别字符串宽度
	LevelWidth int
}{
	ChanSize:        4096,
	CallerSkipStart: 2,
	CallerSkipLimit: 15,
	DefaultTag:      "MAIN",
	DirPerm:         0755,
	FilePerm:        0644,
	LevelWidth:      6,
}

// ============================================================================
// 日志级别相关函数
// ============================================================================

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
	case "WARN":
		return WarnLevel
	case "ERROR":
		return ErrorLevel
	case "FATAL":
		return FatalLevel
	default:
		return InfoLevel
	}
}

// ============================================================================
// 构造函数
// ============================================================================

// New 创建新的日志记录器
func New(cfg Config) *Logger {
	maxFiles := defaultMaxFiles
	maxSize := defaultMaxSize
	if cfg.Rotate != nil {
		maxFiles = *cfg.Rotate
	}
	if cfg.MaxSize > 0 {
		maxSize = cfg.MaxSize
	}

	logger := &Logger{
		consoleLevel: ParseLogLevel(cfg.ConsoleLevel),
		fileLevel:    ParseLogLevel(cfg.FileLevel),
		consoleOut:   os.Stdout,
		tag:          cfg.Tag,
		logChan:      make(chan *logEntry, LoggerConfig.ChanSize),
		quit:         make(chan struct{}),
		done:         make(chan struct{}),
	}

	if cfg.LogFile != "" {
		rw, err := newRotateWriter(cfg.LogFile, maxSize, maxFiles)
		if err != nil {
			panic(fmt.Sprintf("创建日志写入器失败：%v", err))
		}
		logger.fileOut = rw
	}

	go logger.processQueue()
	return logger
}

// ============================================================================
// 内部日志方法
// ============================================================================

// processQueue 后台循环处理日志队列
func (l *Logger) processQueue() {
	defer close(l.done)
	for {
		select {
		case entry := <-l.logChan:
			l.writeEntry(entry)
			if entry.done != nil {
				close(entry.done)
			}
		case <-l.quit:
			for {
				select {
				case entry := <-l.logChan:
					l.writeEntry(entry)
					if entry.done != nil {
						close(entry.done)
					}
				default:
					return
				}
			}
		}
	}
}

// writeEntry 实际执行写入操作（带文件错误处理）
func (l *Logger) writeEntry(entry *logEntry) {
	// 处理 tag 默认值
	tag := entry.tag
	if tag == "" {
		tag = LoggerConfig.DefaultTag
	}

	formattedMsg := l.formatMessage(entry.level, tag, entry.msg, entry.file, entry.line)

	l.mu.RLock()
	defer l.mu.RUnlock()

	if entry.level >= l.consoleLevel {
		fmt.Fprintln(l.consoleOut, formattedMsg)
	}

	if l.fileOut != nil && entry.level >= l.fileLevel {
		_, err := fmt.Fprintln(l.fileOut, formattedMsg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "日志文件写入失败，回退到 stderr: %v\n", err)
			fmt.Fprintln(os.Stderr, formattedMsg)
		}
	}
}

// log 内部日志方法（推入异步队列）
func (l *Logger) log(level LogLevel, tag string, msg string) {
	file, line := findCaller()

	// 如果 tag 为空，使用 logger 的默认 tag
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

// formatMessage 格式化日志消息（纯函数，调用方需保证 tag 非空）
// 格式：[2026-04-19 11:17:46] [TAG] FATAL  | file.go:123: test message
func (l *Logger) formatMessage(level LogLevel, tag string, message string, file string, line int) string {
	timestamp := time.Now().Format("2006-01-02 15:04:05")
	shortFile := filepath.Base(file)
	levelStr := fmt.Sprintf("%-*s", LoggerConfig.LevelWidth, level.String())

	return fmt.Sprintf("[%s] [%s] %s| %s:%d: %s",
		timestamp, tag, levelStr, shortFile, line, message)
}

// findCaller 查找真正的调用者位置
func findCaller() (string, int) {
	for i := LoggerConfig.CallerSkipStart; i < LoggerConfig.CallerSkipLimit; i++ {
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

// ============================================================================
// 公共日志方法
// ============================================================================

// Tracef 记录 TRACE 级别日志（格式化）
func (l *Logger) Tracef(format string, args ...interface{}) {
	l.log(TraceLevel, "", fmt.Sprintf(format, args...))
}

// Debugf 记录 DEBUG 级别日志（格式化）
func (l *Logger) Debugf(format string, args ...interface{}) {
	l.log(DebugLevel, "", fmt.Sprintf(format, args...))
}

// Infof 记录 INFO 级别日志（格式化）
func (l *Logger) Infof(format string, args ...interface{}) {
	l.log(InfoLevel, "", fmt.Sprintf(format, args...))
}

// Warnf 记录 WARN 级别日志（格式化）
func (l *Logger) Warnf(format string, args ...interface{}) {
	l.log(WarnLevel, "", fmt.Sprintf(format, args...))
}

// Errorf 记录 ERROR 级别日志（格式化）
func (l *Logger) Errorf(format string, args ...interface{}) {
	l.log(ErrorLevel, "", fmt.Sprintf(format, args...))
}

// Fatalf 记录 FATAL 级别日志（格式化）
func (l *Logger) Fatalf(format string, args ...interface{}) {
	l.log(FatalLevel, "", fmt.Sprintf(format, args...))
}

// ============================================================================
// 配置方法
// ============================================================================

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

// ============================================================================
// WithTag
// ============================================================================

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

// ============================================================================
// Flush
// ============================================================================

// Flush 刷新日志队列（等待所有待处理日志写入完成）
// 主要用于测试和优雅关闭
func (l *Logger) Flush() {
	// 发送一个带 done channel 的哨兵条目，阻塞等待消费者处理完成
	done := make(chan struct{})
	l.logChan <- &logEntry{
		level: TraceLevel,
		tag:   flushTag,
		msg:   "",
		file:  "",
		line:  0,
		done:  done,
	}
	<-done
}

// ============================================================================
// Close
// ============================================================================

// Close 关闭日志记录器
func (l *Logger) Close() error {
	l.once.Do(func() {
		close(l.quit)
		<-l.done // 等待 goroutine 退出
	})

	l.mu.Lock()
	defer l.mu.Unlock()

	if rw, ok := l.fileOut.(*rotateWriter); ok && rw != nil {
		return rw.Close()
	}
	return nil
}

// ============================================================================
// DefaultLogger 和包级别便捷函数
// ============================================================================

// DefaultLogger 默认日志记录器
var DefaultLogger = New(Config{
	ConsoleLevel: "INFO",
	FileLevel:    "DEBUG",
	Tag:          "wg-quick-win",
})

// WithTag 创建带标签的日志记录器
func WithTag(tag string) *Logger {
	return DefaultLogger.WithTag(tag)
}

// ============================================================================
// rotateWriter - 日志轮转写入器
// ============================================================================

// rotateWriter 负责日志文件的创建、写入、轮转和关闭
type rotateWriter struct {
	mu          sync.Mutex
	file        *os.File
	path        string
	maxSize     int64
	currentSize int64
	maxFiles    int // 保留的备份文件数量
}

// newRotateWriter 创建新的 rotateWriter，负责打开日志文件
func newRotateWriter(path string, maxSize int64, maxFiles int) (*rotateWriter, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, LoggerConfig.DirPerm); err != nil {
		return nil, fmt.Errorf("创建日志目录失败: %w", err)
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, LoggerConfig.FilePerm)
	if err != nil {
		return nil, fmt.Errorf("打开日志文件失败: %w", err)
	}

	rw := &rotateWriter{
		file:     file,
		path:     path,
		maxSize:  maxSize,
		maxFiles: maxFiles,
	}

	info, err := file.Stat()
	if err != nil {
		return rw, nil
	}
	rw.currentSize = info.Size()
	return rw, nil
}

// Write 写入数据，检查是否需要轮转
func (rw *rotateWriter) Write(p []byte) (n int, err error) {
	rw.mu.Lock()
	defer rw.mu.Unlock()

	if rw.currentSize+int64(len(p)) <= rw.maxSize {
		n, err = rw.file.Write(p)
		rw.currentSize += int64(n)
		return n, err
	}

	// maxFiles <= 0 时不执行轮转，直接写入（但会重置大小计数以避免重复触发）
	if rw.maxFiles <= 0 {
		rw.currentSize = 0
		n, err = rw.file.Write(p)
		rw.currentSize += int64(n)
		return n, err
	}

	if err := rw.rotate(); err != nil {
		return 0, err
	}

	n, err = rw.file.Write(p)
	rw.currentSize += int64(n)
	return n, err
}

// Close 关闭底层文件
func (rw *rotateWriter) Close() error {
	rw.mu.Lock()
	defer rw.mu.Unlock()

	if rw.file == nil {
		return nil
	}
	return rw.file.Close()
}

// rotate 执行日志轮转：将当前文件重命名为 .1，创建新文件
func (rw *rotateWriter) rotate() error {
	if rw.file != nil {
		rw.file.Close()
	}

	for i := rw.maxFiles; i >= 1; i-- {
		oldPath := fmt.Sprintf("%s.%d", rw.path, i)
		_, err := os.Stat(oldPath)
		if err != nil {
			continue
		}
		if i >= rw.maxFiles {
			os.Remove(oldPath)
			continue
		}
		newPath := fmt.Sprintf("%s.%d", rw.path, i+1)
		os.Rename(oldPath, newPath)
	}

	rotatedPath := rw.path + ".1"
	if err := os.Rename(rw.path, rotatedPath); err != nil {
		return fmt.Errorf("轮转日志文件失败: %w", err)
	}

	newFile, err := os.OpenFile(rw.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, LoggerConfig.FilePerm)
	if err != nil {
		return fmt.Errorf("创建新日志文件失败: %w", err)
	}

	rw.file = newFile
	rw.currentSize = 0
	return nil
}
