// Package comthread runs COM calls on dedicated OS-locked MTA or STA threads
// to prevent RPC_E_CHANGED_MODE and goroutine thread-migration faults.
package comthread

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

const (
	coInitMultithreaded     uint32 = 0x0
	coInitApartmentThreaded uint32 = 0x2
	rpcEChangedMode         uint32 = 0x80010106
	sOK                     uint32 = 0x00000000
	sFalse                  uint32 = 0x00000001
)

var (
	ole32              = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")

	// ErrWorkerClosed is returned when submitting work to a closed Worker.
	ErrWorkerClosed = errors.New("comthread: worker closed")
)

type task struct {
	ctx context.Context
	fn  func() error
	res chan error
}

// Worker serializes COM closures onto a single OS thread initialized as MTA or STA.
type Worker struct {
	tasks  chan task
	quit   chan struct{}
	done   chan struct{}
	closed sync.Once
}

// NewMTA creates a dedicated multithreaded apartment (MTA) COM worker thread.
func NewMTA() (*Worker, error) {
	return newWorker(coInitMultithreaded)
}

// NewSTA creates a dedicated single-threaded apartment (STA) COM worker thread.
func NewSTA() (*Worker, error) {
	return newWorker(coInitApartmentThreaded)
}

func newWorker(coInit uint32) (*Worker, error) {
	w := &Worker{
		tasks: make(chan task),
		quit:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	initErr := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(w.done)

		hr, _, _ := procCoInitializeEx.Call(0, uintptr(coInit))
		code := uint32(hr)
		shouldUninit := code == sOK || code == sFalse
		if !shouldUninit && code != rpcEChangedMode {
			initErr <- fmt.Errorf("CoInitializeEx(0x%x) failed: 0x%08x", coInit, code)
			return
		}
		if shouldUninit {
			defer procCoUninitialize.Call()
		}
		initErr <- nil

		for {
			select {
			case <-w.quit:
				return
			case t := <-w.tasks:
				if t.ctx != nil && t.ctx.Err() != nil {
					t.res <- t.ctx.Err()
					continue
				}
				t.res <- t.fn()
			}
		}
	}()

	if err := <-initErr; err != nil {
		return nil, err
	}
	return w, nil
}

// Do runs fn synchronously on the worker's locked COM OS thread.
func (w *Worker) Do(ctx context.Context, fn func() error) error {
	if w == nil {
		return ErrWorkerClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	t := task{
		ctx: ctx,
		fn:  fn,
		res: make(chan error, 1),
	}
	select {
	case <-w.quit:
		return ErrWorkerClosed
	case <-w.done:
		return ErrWorkerClosed
	case <-ctx.Done():
		return ctx.Err()
	case w.tasks <- t:
	}

	select {
	case err := <-t.res:
		return err
	case <-w.done:
		return ErrWorkerClosed
	}
}

// Close shuts down the worker thread and uninitializes COM.
func (w *Worker) Close() {
	if w == nil {
		return
	}
	w.closed.Do(func() {
		close(w.quit)
		<-w.done
	})
}
