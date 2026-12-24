package client

import "sync"

type queue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	tasks  []task
	retry  []task
	open   int
	closed bool
}

func newQueue(tasks []task) *queue {
	q := &queue{tasks: tasks, open: len(tasks)}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *queue) take() (task, bool) {
	if n := len(q.retry); n > 0 {
		t := q.retry[n-1]
		q.retry = q.retry[:n-1]
		return t, true
	}
	if len(q.tasks) > 0 {
		t := q.tasks[0]
		q.tasks = q.tasks[1:]
		return t, true
	}
	return task{}, false
}

func (q *queue) tryPop() (task, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return task{}, false
	}
	return q.take()
}

func (q *queue) pop() (task, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for !q.closed && q.open > 0 {
		if t, ok := q.take(); ok {
			return t, true
		}
		q.cond.Wait()
	}
	return task{}, false
}

func (q *queue) complete() {
	q.mu.Lock()
	q.open--
	done := q.open == 0
	q.mu.Unlock()
	if done {
		q.cond.Broadcast()
	}
}

func (q *queue) add(t task) {
	q.mu.Lock()
	q.open++
	q.retry = append(q.retry, t)
	q.mu.Unlock()
	q.cond.Signal()
}

func (q *queue) putBack(t task) {
	t.again = true
	q.mu.Lock()
	q.retry = append(q.retry, t)
	q.mu.Unlock()
	q.cond.Signal()
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cond.Broadcast()
}

func (q *queue) finished() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.open == 0
}
