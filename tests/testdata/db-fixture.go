// Create the disposable VM's database credentials using DeployCP's normal format.
package main

import (
	"fmt"
	"log"
	"os"
	"strconv"

	"deploycp/internal/utils"
	"github.com/joho/godotenv"
)

func main() {
	values, err := godotenv.Read("/etc/deploycp/config.env")
	if err != nil || values["SESSION_SECRET"] == "" {
		log.Fatal("missing fixture configuration")
	}
	if values["DATA_SECRET"] != "" {
		values["SESSION_SECRET"] = values["DATA_SECRET"]
	}
	if len(os.Args) > 1 {
		id, e := strconv.ParseUint(os.Args[1], 10, 64)
		if e != nil || id == 0 {
			log.Fatal("invalid fixture id")
		}
		secret := fmt.Sprintf("deploycp/env/v1/%d/6/CLIENT/%s", id, values["SESSION_SECRET"])
		if len(os.Args) == 3 {
			plain, e := utils.DecryptString(secret, os.Args[2])
			if e != nil || plain != "preserve-env" {
				log.Fatal("environment changed")
			}
			return
		}
		ciphertext, e := utils.EncryptString(secret, "preserve-env")
		if e != nil {
			log.Fatal(e)
		}
		fmt.Println(ciphertext)
		return
	}
	text, err := utils.EncryptString(values["SESSION_SECRET"], "Lab-Only-SQL-1345")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(text)
}
