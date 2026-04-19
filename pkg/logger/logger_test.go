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
		{CriticalLevel, "CRITICAL"},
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
		{"critical", CriticalLevel},
		{"CRITICAL", CriticalLevel},
		{"fatal", CriticalLevel},
		{"FATAL", CriticalLevel},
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
	// 使用多路写入器，同时输出到控制台和 buf
	logger.consoleOut = newMultiWriter(os.Stdout, &buf)
	logger.fileOut = &buf

	logger.Trace("trace message")
	logger.Debug("debug message")
	logger.Info("info message")
	logger.Warn("warn message")
	logger.Error("error message")
	logger.Critical("critical message")

	output := buf.String()

	expectedLevels := []string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "CRITICAL"}
	expectedMessages := []string{"trace message", "debug message", "info message", "warn message", "error message", "critical message"}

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

	logger.Info("test message")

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

	// 首先使用原始 logger 记录
	logger.Info("main message")

	ddnsLogger := logger.WithTag("DDNS")
	ddnsLogger.Info("DDNS started")

	uapiLogger := logger.WithTag("UAPI")
	uapiLogger.Debug("UAPI connected")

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

	logger.Trace("trace should be filtered")
	logger.Debug("debug should be filtered")
	logger.Info("info should be filtered")
	logger.Warn("warn should pass")
	logger.Error("error should pass")
	logger.Critical("critical should pass")

	consoleOutput := consoleBuf.String()
	fileOutput := fileBuf.String()

	// 验证控制台输出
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
	if !strings.Contains(consoleOutput, "critical should pass") {
		t.Error("CRITICAL should pass on console")
	}

	// 验证文件输出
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
	if !strings.Contains(fileOutput, "critical should pass") {
		t.Error("CRITICAL should pass on file")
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

	// 测试级别过滤：INFO < ERROR，应该被过滤
	logger.Info("before level change")
	if strings.Contains(consoleBuf.String(), "before level change") {
		t.Error("INFO should be filtered at ERROR consoleLevel")
	}
	if strings.Contains(fileBuf.String(), "before level change") {
		t.Error("INFO should be filtered at ERROR fileLevel")
	}

	// 修改控制台级别为 INFO
	logger.SetConsoleLevel(InfoLevel)
	consoleBuf.Reset()
	fileBuf.Reset()

	// 现在 INFO 应该能通过控制台输出
	logger.Info("after console level change")
	if !strings.Contains(consoleBuf.String(), "after console level change") {
		t.Error("INFO should pass after console level change")
	}
	// 但 fileLevel 还是 ERROR，所以文件输出应该被过滤
	if strings.Contains(fileBuf.String(), "after console level change") {
		t.Error("INFO should still be filtered by fileLevel ERROR")
	}

	// 修改文件级别为 INFO
	logger.SetFileLevel(InfoLevel)
	consoleBuf.Reset()
	fileBuf.Reset()

	// 现在 INFO 应该能通过两个输出
	logger.Info("after both levels changed")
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
	// fileOut 单独使用文件

	logger.Debug("debug to file only")
	logger.Info("info to both")
	logger.Error("error to both")

	logger.Close()

	content, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("Failed to read log file: %v", err)
	}

	output := string(content)

	// 验证文件包含 DEBUG 及以上级别的日志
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

	Info("global info message")
	Errorf("global %s message", "error")

	output := buf.String()

	if !strings.Contains(output, "global info message") {
		t.Error("Global Info should work")
	}
	if !strings.Contains(output, "global error message") {
		t.Error("Global Errorf should work")
	}
	if !strings.Contains(output, "[WG-QUICK-WIN]") {
		t.Error("Default logger should have WG-QUICK-WIN tag")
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

	logger.Info("test caller location")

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
