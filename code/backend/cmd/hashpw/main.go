// Command hashpw prints a password hash for ADMIN_PASSWORD_HASH.
//
// It reads the password from the first line of standard input, so the
// password never appears in the process list or shell history:
//
//	read -rs PW && printf '%s\n' "$PW" | go run ./cmd/hashpw && unset PW
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"todoapp/internal/password"
)

const minLen = 12

func main() {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(os.Stderr, "hashpw: read password from stdin:", err)
		os.Exit(1)
	}
	pw := strings.TrimRight(line, "\r\n")
	if len(pw) < minLen {
		fmt.Fprintf(os.Stderr, "hashpw: password must be at least %d characters\n", minLen)
		os.Exit(1)
	}
	h, err := password.Hash(pw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "hashpw:", err)
		os.Exit(1)
	}
	fmt.Println(h)
}
