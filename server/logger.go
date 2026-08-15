package server

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
)

type ServerLogger interface {
	Error(v ...interface{}) error
	Warning(v ...interface{}) error
	Info(v ...interface{}) error

	Errorf(format string, a ...interface{}) error
	Warningf(format string, a ...interface{}) error
	Infof(format string, a ...interface{}) error
}

var (
	logger      ServerLogger
	loggerMutex sync.Mutex
)

func init() {
	logger = &DefaultLogger{}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))
}

func SetLogger(l ServerLogger) {
	loggerMutex.Lock()
	defer loggerMutex.Unlock()
	logger = l
}

type DefaultLogger struct{}

type Level int

const (
	Error   Level = 3
	Warning Level = 4
	Info    Level = 6
)

func (l Level) String() string {
	switch l {
	case Error:
		return "Error"
	case Warning:
		return "Warning"
	case Info:
		return "Info"
	}
	return "Unknown log level"
}

func (l DefaultLogger) log(level Level, v ...interface{}) {
	msg := strings.TrimSpace(fmt.Sprintln(v...))
	switch level {
	case Error:
		slog.Error(msg)
	case Warning:
		slog.Warn(msg)
	default:
		slog.Info(msg)
	}
}

func (l DefaultLogger) logf(level Level, format string, v ...interface{}) {
	l.log(level, fmt.Sprintf(format, v...))
}

func (l DefaultLogger) Error(v ...interface{}) error {
	l.log(Error, v...)
	return nil
}
func (l DefaultLogger) Warning(v ...interface{}) error {
	l.log(Warning, v...)
	return nil
}
func (l DefaultLogger) Info(v ...interface{}) error {
	l.log(Info, v...)
	return nil
}

func (l DefaultLogger) Errorf(format string, a ...interface{}) error {
	l.logf(Error, format, a...)
	return nil
}
func (l DefaultLogger) Warningf(format string, a ...interface{}) error {
	l.logf(Warning, format, a...)
	return nil
}
func (l DefaultLogger) Infof(format string, a ...interface{}) error {
	l.logf(Info, format, a...)
	return nil
}

func logEvent(level slog.Level, msg string, args ...any) {
	slog.Log(context.Background(), level, msg, args...)
	loggerMutex.Lock()
	l := logger
	loggerMutex.Unlock()
	if l == nil {
		return
	}
	if _, isDefault := l.(*DefaultLogger); isDefault {
		return
	}
	line := compactLog(msg, args...)
	if level >= slog.LevelError {
		l.Error(line)
		return
	}
	if level >= slog.LevelWarn {
		l.Warning(line)
		return
	}
	l.Info(line)
}

func compactLog(msg string, args ...any) string {
	var b strings.Builder
	b.WriteString(msg)
	for i := 0; i+1 < len(args); i += 2 {
		b.WriteByte(' ')
		fmt.Fprintf(&b, "%v=%v", args[i], args[i+1])
	}
	return b.String()
}
