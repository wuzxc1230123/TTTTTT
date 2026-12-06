package main

import (
	"fmt"
	"os"

	"golang.org/x/crypto/bcrypt"
)

func main() {
	err := bcrypt.CompareHashAndPassword([]byte(os.Args[1]), []byte(os.Args[2]))
	fmt.Println("password matches:", err == nil)
}
