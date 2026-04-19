package logger

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
		{"unknown", InfoLevel}, // 默认值
		{"", InfoLevel},        // 默认值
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
	logger.consoleOut = &buf
	logger.fileOut = &buf

	// 测试各级别日志
	logger.Trace("trace message")
	logger.Debug("debug message")
	logger.Info("info message")
	logger.Warn("warn message")
	logger.Error("error message")
	logger.Critical("critical message")

	output := buf.String()

	// 验证日志输出包含预期的级别和消息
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

	// 验证标签
	if !strings.Contains(output, "[TEST]") {
		t.Errorf("Output should contain tag [TEST]")
	}

	// 验证时间戳格式 [YYYY.MM.DD HH:MM]
	if !strings.Contains(output, "[20") {
		t.Errorf("Output should contain timestamp")
	}
}

// TestLoggerFormat 测试日志格式
func TestLoggerFormat(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "FORMAT-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = &buf

	logger.Info("test message")

	output := buf.String()

	// 验证格式：[timestamp] [tag] LEVEL | file:line: message
	parts := []string{
		"[",               // 时间戳开始
		"] [FORMAT-TEST]", // 标签
		"INFO",            // 级别
		"|",               // 分隔符
		"test message",    // 消息
	}

	for _, part := range parts {
		if !strings.Contains(output, part) {
			t.Errorf("Output should contain %v, got: %v", part, output)
		}
	}
}

// TestLoggerFormatf 测试格式化日志
func TestLoggerFormatf(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "FORMATF-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = &buf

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
}

// TestLoggerWithTag 测试 WithTag 功能
func TestLoggerWithTag(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "MAIN",
	}

	logger := New(cfg)
	logger.consoleOut = &buf

	// 首先使用原始 logger 记录
	logger.Info("main message")

	// 创建带标签的子记录器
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

	// 验证原始 logger 的 tag 不变
	if !strings.Contains(output, "[MAIN]") {
		t.Errorf("Original logger should keep [MAIN] tag")
	}
}

// TestLoggerLevelFilter 测试日志级别过滤
func TestLoggerLevelFilter(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "WARN", // 只输出 WARN 及以上级别
		Tag:          "LEVEL-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = &buf

	logger.Trace("trace should be filtered")
	logger.Debug("debug should be filtered")
	logger.Info("info should be filtered")
	logger.Warn("warn should pass")
	logger.Error("error should pass")
	logger.Critical("critical should pass")

	output := buf.String()

	// 验证被过滤的级别不在输出中
	if strings.Contains(output, "trace should be filtered") {
		t.Error("TRACE should be filtered")
	}
	if strings.Contains(output, "debug should be filtered") {
		t.Error("DEBUG should be filtered")
	}
	if strings.Contains(output, "info should be filtered") {
		t.Error("INFO should be filtered")
	}

	// 验证通过的级别在输出中
	if !strings.Contains(output, "warn should pass") {
		t.Error("WARN should pass")
	}
	if !strings.Contains(output, "error should pass") {
		t.Error("ERROR should pass")
	}
	if !strings.Contains(output, "critical should pass") {
		t.Error("CRITICAL should pass")
	}
}

// TestLoggerSetLevel 测试动态设置日志级别
func TestLoggerSetLevel(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "ERROR",
		Tag:          "SETLEVEL-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = &buf

	// 初始级别为 ERROR，INFO 应该被过滤
	logger.Info("before level change")
	if strings.Contains(buf.String(), "before level change") {
		t.Error("INFO should be filtered at ERROR level")
	}

	// 动态修改级别
	logger.SetConsoleLevel(InfoLevel)
	buf.Reset()

	logger.Info("after level change")
	if !strings.Contains(buf.String(), "after level change") {
		t.Error("INFO should pass after level change")
	}
}

// TestLoggerFileOutput 测试文件输出
func TestLoggerFileOutput(t *testing.T) {
	// 创建临时目录
	tmpDir := t.TempDir()
	logFile := filepath.Join(tmpDir, "test.log")

	cfg := Config{
		ConsoleLevel: "ERROR", // 控制台只输出 ERROR
		FileLevel:    "DEBUG", // 文件输出 DEBUG 及以上
		LogFile:      logFile,
		Tag:          "FILE-TEST",
	}

	logger := New(cfg)

	logger.Debug("debug to file")
	logger.Info("info to file")
	logger.Error("error to both")

	// 关闭 logger 以确保文件内容写入
	logger.Close()

	// 读取日志文件内容
	content, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("Failed to read log file: %v", err)
	}

	output := string(content)

	// 验证文件包含所有级别的日志
	expectedMessages := []string{"debug to file", "info to file", "error to both"}
	for _, msg := range expectedMessages {
		if !strings.Contains(output, msg) {
			t.Errorf("Log file should contain %v, got: %v", msg, output)
		}
	}
}

// TestLoggerDefaultLogger 测试默认日志记录器
func TestLoggerDefaultLogger(t *testing.T) {
	// 测试全局函数
	var buf bytes.Buffer
	oldOut := DefaultLogger.consoleOut
	DefaultLogger.consoleOut = &buf
	defer func() { DefaultLogger.consoleOut = oldOut }()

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
}

// TestLoggerCallerLocation 测试调用者位置获取
func TestLoggerCallerLocation(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "CALLER-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = &buf

	logger.Info("test caller location")

	output := buf.String()

	// 验证包含文件名和行号信息（格式：file.go:line:）
	if !strings.Contains(output, ".go:") {
		t.Errorf("Output should contain file location, got: %v", output)
	}
}

// TestLoggerConcurrent 测试并发安全性
func TestLoggerConcurrent(t *testing.T) {
	var buf bytes.Buffer

	cfg := Config{
		ConsoleLevel: "DEBUG",
		Tag:          "CONCURRENT-TEST",
	}

	logger := New(cfg)
	logger.consoleOut = &buf

	// 启动多个 goroutine 同时写日志
	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(id int) {
			goLogger := logger.WithTag("GO-" + string(rune('0'+id)))
			for j := 0; j < 100; j++ {
				goLogger.Infof("message %d from goroutine %d", j, id)
			}
			done <- true
		}(i)
	}

	// 等待所有 goroutine 完成
	for i := 0; i < 10; i++ {
		<-done
	}

	// 验证没有 panic 且输出了日志
	output := buf.String()
	if len(output) == 0 {
		t.Error("Concurrent logging should produce output")
	}
}
