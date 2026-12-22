// Command admin-init creates an operator account file without accepting secrets in argv.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/Eleanor1018/NoraAPI/internal/auth"
	"golang.org/x/term"
)

func main() {
	out := flag.String("out", "", "path for a new account file")
	flag.Parse()
	if *out == "" || flag.NArg() != 0 {
		log.Fatal("usage: admin-init -out <new-file>")
	}
	account, err := readAccount()
	if err != nil {
		log.Fatal(err)
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		log.Fatal(err)
	}
	err = json.NewEncoder(f).Encode(account)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		_ = os.Remove(*out)
		log.Fatal("could not write account file")
	}
	fmt.Println("Administrator account created.")
}

func readAccount() (*auth.Account, error) {
	fd := int(os.Stdin.Fd())
	in := bufio.NewScanner(os.Stdin)
	tty := term.IsTerminal(fd)
	if tty {
		fmt.Fprint(os.Stderr, "Account email: ")
	}
	if !in.Scan() {
		return nil, errors.New("missing account")
	}
	email := in.Text()
	if tty {
		fmt.Fprint(os.Stderr, "Password: ")
		password, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return nil, err
		}
		return auth.NewAccount(email, string(password))
	}
	if !in.Scan() {
		return nil, errors.New("missing password")
	}
	return auth.NewAccount(email, in.Text())
}
