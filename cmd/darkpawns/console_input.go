package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"sync"
)

type consoleInputContextKey struct{}

type consoleLine struct {
	value string
	err   error
}

type consoleLineReader struct {
	lines  chan consoleLine
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	ended  error
}

type consoleInputState struct {
	mu     sync.Mutex
	reader *consoleLineReader
}

func newConsoleInputState() *consoleInputState { return &consoleInputState{} }

func (s *consoleInputState) lineReader(in io.Reader) *consoleLineReader {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reader == nil {
		ctx, cancel := context.WithCancel(context.Background())
		s.reader = &consoleLineReader{lines: make(chan consoleLine), ctx: ctx, cancel: cancel}
		go func(reader *consoleLineReader) {
			scanner := bufio.NewScanner(in)
			for scanner.Scan() {
				select {
				case reader.lines <- consoleLine{value: scanner.Text()}:
				case <-reader.ctx.Done():
					return
				}
			}
			err := scanner.Err()
			if err == nil {
				err = io.EOF
			}
			reader.mu.Lock()
			reader.ended = err
			reader.mu.Unlock()
			select {
			case reader.lines <- consoleLine{err: err}:
			case <-reader.ctx.Done():
			}
		}(s.reader)
	}
	return s.reader
}

func (s *consoleInputState) readLine(ctx context.Context, in io.Reader) (string, error) {
	reader := s.lineReader(in)
	reader.mu.Lock()
	ended := reader.ended
	reader.mu.Unlock()
	if ended != nil {
		return "", ended
	}
	select {
	case next := <-reader.lines:
		return next.value, next.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *consoleInputState) started() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reader != nil
}

func (s *consoleInputState) close() {
	s.mu.Lock()
	reader := s.reader
	s.mu.Unlock()
	if reader != nil {
		reader.cancel()
	}
}

func consoleInputFor(ctx context.Context) (*consoleInputState, bool) {
	if input, ok := ctx.Value(consoleInputContextKey{}).(*consoleInputState); ok && input != nil {
		return input, false
	}
	return newConsoleInputState(), true
}

func withConsoleInput(ctx context.Context, input *consoleInputState) context.Context {
	return context.WithValue(ctx, consoleInputContextKey{}, input)
}

func explorerInputError(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
