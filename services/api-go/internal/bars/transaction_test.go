package bars

import (
	"strings"
	"testing"
	"time"
)

func TestWithTransactionBlocksDirectImport(t *testing.T) {
	store := New(t.TempDir())
	entered := make(chan struct{})
	release := make(chan struct{})
	txDone := make(chan error, 1)
	go func() {
		txDone <- store.WithTransaction(func(tx *Tx) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	started := make(chan struct{})
	importDone := make(chan error, 1)
	go func() {
		close(started)
		_, err := store.ImportCSVWithMeta("RELIANCE", strings.NewReader("ts,open,high,low,close,volume\n10,100,101,99,100,10\n"), MetaInput{Source: "direct"})
		importDone <- err
	}()
	<-started
	select {
	case err := <-importDone:
		t.Fatalf("direct import completed while transaction held the store lock: err=%v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	if err := <-txDone; err != nil {
		t.Fatalf("transaction: %v", err)
	}
	if err := <-importDone; err != nil {
		t.Fatalf("direct import after transaction: %v", err)
	}
	data, err := store.Load("RELIANCE")
	if err != nil || len(data) != 1 || data[0].Close != 100 {
		t.Fatalf("stored bars = %+v err=%v", data, err)
	}
}
