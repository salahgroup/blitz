package version

import (
	"strconv"
	"strings"
)

var Number = "dev"

func parse(v string) (n [3]int, ok bool) {
	p := strings.Split(v, ".")
	if len(p) != 3 {
		return n, false
	}
	for i, s := range p {
		k, err := strconv.Atoi(s)
		if err != nil || k < 0 || strconv.Itoa(k) != s {
			return n, false
		}
		n[i] = k
	}
	return n, true
}

func Valid(v string) bool { _, ok := parse(v); return ok }

func Newer(a, b string) bool {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}
