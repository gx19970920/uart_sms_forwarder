package service

import (
	"bufio"
	"strings"
	"testing"
)

func TestReadLineBounded(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("short\n" + strings.Repeat("x", 128) + "\nnext\n"))

	line, tooLong, err := readLineBounded(r, 32)
	if err != nil || tooLong || line != "short\n" {
		t.Fatalf("line1 got (%q, %v, %v)", line, tooLong, err)
	}

	_, tooLong, err = readLineBounded(r, 32)
	if err != nil || !tooLong {
		t.Fatalf("line2 expected tooLong=true, err=nil, got (%v, %v)", tooLong, err)
	}

	line, tooLong, err = readLineBounded(r, 32)
	if err != nil || tooLong || line != "next\n" {
		t.Fatalf("line3 got (%q, %v, %v)", line, tooLong, err)
	}
}
