package comthread

import (
	"context"
	"errors"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
)

var (
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
)

func currentTID() uint32 {
	id, _, _ := procGetCurrentThreadID.Call()
	return uint32(id)
}

func TestWorkerThreadPinningAndSerialization(t *testing.T) {
	for _, tc := range []struct {
		name string
		new  func() (*Worker, error)
	}{
		{name: "MTA", new: NewMTA},
		{name: "STA", new: NewSTA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := tc.new()
			if err != nil {
				t.Fatalf("new worker: %v", err)
			}
			defer w.Close()

			var tids [10]uint32
			var wg sync.WaitGroup
			for i := range tids {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					if err := w.Do(context.Background(), func() error {
						tids[idx] = currentTID()
						return nil
					}); err != nil {
						t.Errorf("Do(%d) failed: %v", idx, err)
					}
				}(i)
			}
			wg.Wait()

			first := tids[0]
			if first == 0 {
				t.Fatal("expected non-zero OS thread id")
			}
			for i, tid := range tids {
				if tid != first {
					t.Fatalf("task %d ran on tid %d, want %d", i, tid, first)
				}
			}

			wantErr := errors.New("boom")
			if err := w.Do(context.Background(), func() error { return wantErr }); !errors.Is(err, wantErr) {
				t.Fatalf("got err %v, want %v", err, wantErr)
			}

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := w.Do(ctx, func() error { return nil }); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled ctx got %v, want context.Canceled", err)
			}

			w.Close()
			if err := w.Do(context.Background(), func() error { return nil }); !errors.Is(err, ErrWorkerClosed) {
				t.Fatalf("closed worker got %v, want ErrWorkerClosed", err)
			}
		})
	}
}
