package singleton

import "testing"

func TestAcquireExclusive(t *testing.T) {
	key := "test-key-" + t.Name()

	rel1, ok1, err := Acquire(key)
	if err != nil || !ok1 {
		t.Fatalf("第一次應取得: ok=%v err=%v", ok1, err)
	}

	_, ok2, err := Acquire(key)
	if err != nil {
		t.Fatalf("第二次不應報錯: %v", err)
	}
	if ok2 {
		t.Fatal("第二次應被拒（已有實例）")
	}

	rel1() // 釋放第一個

	rel3, ok3, err := Acquire(key)
	if err != nil || !ok3 {
		t.Fatalf("釋放後應可再取得: ok=%v err=%v", ok3, err)
	}
	rel3()
}

func TestAcquireDifferentKeys(t *testing.T) {
	r1, ok1, _ := Acquire("key-A-" + t.Name())
	r2, ok2, _ := Acquire("key-B-" + t.Name())
	if !ok1 || !ok2 {
		t.Fatalf("不同鍵應可並存: %v %v", ok1, ok2)
	}
	r1()
	r2()
}
