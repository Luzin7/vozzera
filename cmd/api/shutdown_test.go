package main

import (
	"sync"
	"testing"
	"time"
)

func TestWaitGroupWithTimeoutReturnsTrueWhenDone(t *testing.T) {
	var wg sync.WaitGroup
	if !waitGroupWithTimeout(&wg, time.Second) {
		t.Fatal("grupo vazio deveria concluir")
	}
}

func TestWaitGroupWithTimeoutReturnsFalseWhenStuck(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	defer wg.Done()
	if waitGroupWithTimeout(&wg, 20*time.Millisecond) {
		t.Fatal("grupo pendente deveria estourar o prazo")
	}
}
