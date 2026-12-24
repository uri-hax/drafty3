package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"

	"gorm.io/gorm"

	"drafty3/endpoints/handler"
	"drafty3/store"
)

// creates an agent user and prints a new key for it, or revokes an agent's keys.
// Give each agent configuration (model, prompt, version) its own name so its work can be told apart.
func main() {
	// get flags and parse them
	usersPath := flag.String("users_db", "", "Path to users.db")
	name := flag.String("name", "", "Unique agent name, e.g. flagger-v1")
	revoke := flag.Bool("revoke", false, "Deactivate every key for this agent instead of creating one")
	flag.Parse()

	if *usersPath == "" || *name == "" {
		log.Fatal("missing required --users_db and --name flags")
	}

	db, err := store.OpenUsers(*usersPath)
	if err != nil {
		log.Fatal(err)
	}

	if *revoke {
		var user store.User
		if err := db.Where("name = ? AND kind = ?", *name, store.KindAgent).Take(&user).Error; err != nil {
			log.Fatalf("agent %s not found", *name)
		}
		res := db.Model(&store.AgentKey{}).Where("idUser = ?", user.IDUser).Update("active", 0)
		if res.Error != nil {
			log.Fatalf("revoke: %v", res.Error)
		}
		log.Printf("Revoked %d key(s) for agent %s", res.RowsAffected, *name)
		return
	}

	// generate a random key
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		log.Fatalf("generate key: %v", err)
	}
	key := "drafty_" + hex.EncodeToString(raw)

	err = db.Transaction(func(tx *gorm.DB) error {
		// reuse the agent's user if it exists so a new key keeps the same identity
		var user store.User
		err := tx.Where("name = ? AND kind = ?", *name, store.KindAgent).Take(&user).Error
		if err == gorm.ErrRecordNotFound {
			user = store.User{Kind: store.KindAgent, Name: name}
			if err := tx.Omit("createdAt").Create(&user).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		return tx.Create(&store.AgentKey{IDUser: user.IDUser, KeyHash: handler.HashToken(key), Active: 1}).Error
	})
	if err != nil {
		log.Fatalf("create agent: %v", err)
	}

	// the key is only shown once
	fmt.Printf("Agent %s key (store it now, it can't be shown again):\n%s\n", *name, key)
}
