package logger

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// multiWriter 是一个简单的多路写入器，同时写入多个目标
type multiWriter struct {
	writers []io.Writer
	mu      sync.Mutex
}

func newMultiWriter(writers ...io.Writer) *multiWriter {
	return &multiWriter{writers: writers}
}

func (m *multiWriter) Write(p []byte) (n int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.writers {
		if n, err := w.Write(p); err != nil {
			return n, err
		}
	}
	return len(p), nil
}

// TestLogLevel 测试日志级别
func TestLogLevel(t *testing.T) {
	tests := []struct {
		level  LogLevel
		expect string
	}{
		{TraceLevel, "TRACE"},
		{DebugLevel, "DEBUG"},
		{InfoLevel, "INFO"},
		{WarnLevel, "WARN"},
		{ErrorLevel, "ERROR"},
		{FatalLevel, "FATAL"},
		{LogLevel(999), "UNKNOWN"},
	}

	for _, tt := range tests {
		t.Run(tt.expect, func(t *testing.T) {
			if got := tt.level.String(); got != tt.expect {
				t.Errorf("String() = %v, want %v", got, tt.expect)
			}
		})
	}
}

// TestParseLogLevel 测试日志级别解析
func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		input  string
		expect LogLevel
	}{
		{"trace", TraceLevel},
		{"TRACE", TraceLevel},
		{"debug", DebugLevel},
		{"DEBUG", DebugLevel},
		{"info", InfoLevel},
		{"INFO", InfoLevel},
		{"warn", WarnLevel},
		{"WARN", WarnLevel},
		{"warning", WarnLevel},
		{"WARNING", WarnLevel},
		{"error", ErrorLevel},
		{"ERROR", ErrorLevel},
		{"fatal", FatalLevel},
		{"FATAL", FatalLevel},
		{"critical", FatalLevel},
		{"CRITICAL", FatalLevel},
		{"unknown", InfoLevel},
		{"", InfoLevel},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := ParseLogLevel(tt.input); got != tt.expect {
				t.Errorf("ParseLogLevel(%v) = %v, want %v", tt.input, got, tt.expect)
			}
		})
	}
}

// TestLoggerBasic 测试基本日志功能
func TestLoggerBasic(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "TRACE",
		FileLevel:    "TRACE",
		Tag:          "TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &buf)
	logger.fileOut = &buf

	logger.Tracef("trace message")
	logger.Debugf("debug message")
	logger.Infof("info message")
	logger.Warnf("warn message")
	logger.Errorf("error message")
	logger.Fatalf("fatal message")

	// 等待异步队列处理完成
	logger.Flush()

	output := buf.String()

	expectedLevels := []string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"}
	expectedMessages := []string{"trace message", "debug message", "info message", "warn message", "error message", "fatal message"}

	for i, level := range expectedLevels {
		if !strings.Contains(output, level) {
			t.Errorf("Output should contain level %v", level)
		}
		if !strings.Contains(output, expectedMessages[i]) {
			t.Errorf("Output should contain message %v", expectedMessages[i])
		}
	}

	if !strings.Contains(output, "[TEST]") {
		t.Errorf("Output should contain tag [TEST]")
	}

	if !strings.Contains(output, "[20") {
		t.Errorf("Output should contain timestamp")
	}

	fmt.Println("=== TestLoggerBasic 输出示例 ===")
}

// TestLoggerFormat 测试日志格式
func TestLoggerFormat(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "FORMAT-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &buf)
	logger.fileOut = &buf

	logger.Infof("test message")
	logger.Flush()

	output := buf.String()

	parts := []string{
		"[",
		"] [FORMAT-TEST]",
		"INFO",
		"|",
		"test message",
	}

	for _, part := range parts {
		if !strings.Contains(output, part) {
			t.Errorf("Output should contain %v, got: %v", part, output)
		}
	}

	fmt.Println("=== TestLoggerFormat 输出示例 ===")
}

// TestLoggerFormatf 测试格式化日志
func TestLoggerFormatf(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "FORMATF-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &buf)
	logger.fileOut = &buf

	logger.Infof("user %s logged in from %s", "alice", "192.168.1.1")
	logger.Debugf("count: %d, ratio: %.2f", 42, 3.14159)
	logger.Flush()

	output := buf.String()

	if !strings.Contains(output, "user alice logged in from 192.168.1.1") {
		t.Errorf("Infof should format correctly, got: %v", output)
	}
	if !strings.Contains(output, "count: 42") {
		t.Errorf("Debugf should format correctly, got: %v", output)
	}
	if !strings.Contains(output, "ratio: 3.14") {
		t.Errorf("Debugf should format correctly, got: %v", output)
	}

	fmt.Println("=== TestLoggerFormatf 输出示例 ===")
}

// TestLoggerWithTag 测试 WithTag 功能
func TestLoggerWithTag(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "MAIN",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &buf)
	logger.fileOut = &buf

	logger.Infof("main message")

	ddnsLogger := logger.WithTag("DDNS")
	ddnsLogger.Infof("DDNS started")

	uapiLogger := logger.WithTag("UAPI")
	uapiLogger.Debugf("UAPI connected")

	logger.Flush()

	output := buf.String()

	if !strings.Contains(output, "[DDNS]") {
		t.Errorf("Output should contain [DDNS] tag")
	}
	if !strings.Contains(output, "[UAPI]") {
		t.Errorf("Output should contain [UAPI] tag")
	}
	if !strings.Contains(output, "[MAIN]") {
		t.Errorf("Original logger should keep [MAIN] tag")
	}

	fmt.Println("=== TestLoggerWithTag 输出示例 ===")
}

// TestLoggerLevelFilter 测试日志级别过滤
func TestLoggerLevelFilter(t *testing.T) {
	var consoleBuf, fileBuf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "WARN",
		FileLevel:    "WARN",
		Tag:          "LEVEL-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &consoleBuf)
	logger.fileOut = &fileBuf

	logger.Tracef("trace should be filtered")
	logger.Debugf("debug should be filtered")
	logger.Infof("info should be filtered")
	logger.Warnf("warn should pass")
	logger.Errorf("error should pass")
	logger.Fatalf("fatal should pass")

	logger.Flush()

	consoleOutput := consoleBuf.String()
	fileOutput := fileBuf.String()

	if strings.Contains(consoleOutput, "trace should be filtered") {
		t.Error("TRACE should be filtered")
	}
	if strings.Contains(consoleOutput, "debug should be filtered") {
		t.Error("DEBUG should be filtered")
	}
	if strings.Contains(consoleOutput, "info should be filtered") {
		t.Error("INFO should be filtered")
	}
	if !strings.Contains(consoleOutput, "warn should pass") {
		t.Error("WARN should pass on console")
	}
	if !strings.Contains(consoleOutput, "error should pass") {
		t.Error("ERROR should pass on console")
	}
	if !strings.Contains(consoleOutput, "fatal should pass") {
		t.Error("FATAL should pass on console")
	}

	if strings.Contains(fileOutput, "trace should be filtered") {
		t.Error("TRACE should be filtered on file")
	}
	if strings.Contains(fileOutput, "debug should be filtered") {
		t.Error("DEBUG should be filtered on file")
	}
	if strings.Contains(fileOutput, "info should be filtered") {
		t.Error("INFO should be filtered on file")
	}
	if !strings.Contains(fileOutput, "warn should pass") {
		t.Error("WARN should pass on file")
	}
	if !strings.Contains(fileOutput, "error should pass") {
		t.Error("ERROR should pass on file")
	}
	if !strings.Contains(fileOutput, "fatal should pass") {
		t.Error("FATAL should pass on file")
	}

	fmt.Println("=== TestLoggerLevelFilter 输出示例 ===")
}

// TestLoggerSetLevel 测试动态设置日志级别
func TestLoggerSetLevel(t *testing.T) {
	var consoleBuf, fileBuf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "ERROR",
		FileLevel:    "ERROR",
		Tag:          "SETLEVEL-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &consoleBuf)
	logger.fileOut = &fileBuf

	logger.Infof("before level change")
	logger.Flush()
	if strings.Contains(consoleBuf.String(), "before level change") {
		t.Error("INFO should be filtered at ERROR consoleLevel")
	}
	if strings.Contains(fileBuf.String(), "before level change") {
		t.Error("INFO should be filtered at ERROR fileLevel")
	}

	logger.SetConsoleLevel(InfoLevel)
	consoleBuf.Reset()
	fileBuf.Reset()

	logger.Infof("after console level change")
	logger.Flush()
	if !strings.Contains(consoleBuf.String(), "after console level change") {
		t.Error("INFO should pass after console level change")
	}
	if strings.Contains(fileBuf.String(), "after console level change") {
		t.Error("INFO should still be filtered by fileLevel ERROR")
	}

	logger.SetFileLevel(InfoLevel)
	consoleBuf.Reset()
	fileBuf.Reset()

	logger.Infof("after both levels changed")
	logger.Flush()
	if !strings.Contains(consoleBuf.String(), "after both levels changed") {
		t.Error("INFO should pass after both levels changed")
	}
	if !strings.Contains(fileBuf.String(), "after both levels changed") {
		t.Error("INFO should pass after fileLevel changed")
	}

	fmt.Println("=== TestLoggerSetLevel 输出示例 ===")
}

// TestLoggerFileOutput 测试文件输出
func TestLoggerFileOutput(t *testing.T) {
	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "test.log")

	cfg := Config{
		ConsoleLevel: "INFO",
		FileLevel:    "DEBUG",
		LogFile:      logFile,
		Tag:          "FILE-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &bytes.Buffer{})

	logger.Debugf("debug to file only")
	logger.Infof("info to both")
	logger.Errorf("error to both")

	logger.Flush()
	logger.Close()

	content, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("Failed to read log file: %v", err)
	}

	output := string(content)

	if !strings.Contains(output, "debug to file only") {
		t.Error("Log file should contain DEBUG level")
	}
	if !strings.Contains(output, "info to both") {
		t.Error("Log file should contain INFO level")
	}
	if !strings.Contains(output, "error to both") {
		t.Error("Log file should contain ERROR level")
	}

	fmt.Println("=== TestLoggerFileOutput 文件内容 ===")
}

// TestLoggerDefaultLogger 测试默认日志记录器
func TestLoggerDefaultLogger(t *testing.T) {
	var buf bytes.Buffer
	oldOut := DefaultLogger.consoleOut
	oldFile := DefaultLogger.fileOut
	DefaultLogger.consoleOut = newMultiWriter(os.Stdout, &buf)
	DefaultLogger.fileOut = &buf
	defer func() {
		DefaultLogger.consoleOut = oldOut
		DefaultLogger.fileOut = oldFile
	}()

	Infof("global info message")
	Errorf("global %s message", "error")

	DefaultLogger.Flush()

	output := buf.String()

	if !strings.Contains(output, "global info message") {
		t.Error("Global Info should work")
	}
	if !strings.Contains(output, "global error message") {
		t.Error("Global Errorf should work")
	}
	if !strings.Contains(output, "[wg-quick-win]") {
		t.Error("Default logger should have wg-quick-win tag")
	}

	fmt.Println("=== TestLoggerDefaultLogger 输出示例 ===")
}

// TestLoggerCallerLocation 测试调用者位置获取
func TestLoggerCallerLocation(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "CALLER-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &buf)
	logger.fileOut = &buf

	logger.Infof("test caller location")
	logger.Flush()

	output := buf.String()

	if !strings.Contains(output, ".go:") {
		t.Errorf("Output should contain file location, got: %v", output)
	}

	fmt.Println("=== TestLoggerCallerLocation 输出示例 ===")
}

// TestLoggerConcurrent 测试并发安全性
func TestLoggerConcurrent(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "CONCURRENT-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &buf)
	logger.fileOut = &buf

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(id int) {
			goLogger := logger.WithTag(fmt.Sprintf("GO-%d", id))
			for j := 0; j < 100; j++ {
				goLogger.Infof("message %d from goroutine %d", j, id)
			}
			done <- true
		}(i)
	}

	for i := 0; i < 10; i++ {
		<-done
	}

	logger.Flush()

	output := buf.String()
	if len(output) == 0 {
		t.Error("Concurrent logging should produce output")
	}

	fmt.Println("=== TestLoggerConcurrent 输出示例 (前 10 行) ===")
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := 0; i < 10 && i < len(lines); i++ {
		fmt.Println(lines[i])
	}
	fmt.Printf("... 共 %d 行\n", len(lines))
}

// ptrInt 返回 int 指针的辅助函数
func ptrInt(v int) *int {
	return &v
}

// TestLoggerRotate 测试日志轮转功能
func TestLoggerRotate(t *testing.T) {
	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "rotate.log")

	cfg := Config{
		ConsoleLevel: "INFO",
		FileLevel:    "DEBUG",
		LogFile:      logFile,
		Tag:          "ROTATE-TEST",
		Rotate:       ptrInt(3), // 保留 3 个备份文件
		MaxSize:      100,       // 设置较小的值以便测试轮转
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &bytes.Buffer{})

	// 写入足够多的日志触发轮转
	for i := 0; i < 20; i++ {
		logger.Infof("message %d - this is a longer log line to trigger rotation", i)
	}

	logger.Flush()
	logger.Close()

	// 等待后台 goroutine 退出
	time.Sleep(100 * time.Millisecond)

	// 检查轮转后的文件
	rotatedFile := logFile + ".1"
	if _, err := os.Stat(rotatedFile); os.IsNotExist(err) {
		t.Error("Rotated log file should exist")
	}

	// 检查当前日志文件应该存在且较小
	if _, err := os.Stat(logFile); os.IsNotExist(err) {
		t.Error("Current log file should exist")
	}

	fmt.Println("=== TestLoggerRotate 轮转测试通过 ===")
}

// TestLoggerRotateDisabled 测试禁用日志轮转
func TestLoggerRotateDisabled(t *testing.T) {
	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "norotate.log")

	cfg := Config{
		ConsoleLevel: "INFO",
		FileLevel:    "DEBUG",
		LogFile:      logFile,
		Tag:          "NOROTATE-TEST",
		Rotate:       ptrInt(0), // 禁用轮转
		MaxSize:      100,
	}

	logger := New(cfg)
	logger.consoleOut = newMultiWriter(os.Stdout, &bytes.Buffer{})

	for i := 0; i < 20; i++ {
		logger.Infof("message %d - this is a longer log line", i)
	}

	logger.Flush()
	logger.Close()

	// 检查不应该有轮转文件
	rotatedFile := logFile + ".1"
	if _, err := os.Stat(rotatedFile); !os.IsNotExist(err) {
		t.Error("Rotated log file should NOT exist when rotate is disabled")
	}

	fmt.Println("=== TestLoggerRotateDisabled 禁用轮转测试通过 ===")
}
