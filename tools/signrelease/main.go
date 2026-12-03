// Command signrelease firma checksums.txt para las actualizaciones
// automáticas (ed25519, en base64).
//
//	go run ./tools/signrelease keygen
//	    Crea un par de claves. La pública va a la variable UPDATE_PUBLIC_KEY
//	    del repositorio (se compila en el ejecutable); la privada, al secreto
//	    UPDATE_SIGNING_KEY. Guarda la privada también fuera de GitHub.
//
//	UPDATE_SIGNING_KEY=… go run ./tools/signrelease sign dist/checksums.txt > dist/checksums.txt.sig
//	UPDATE_PUBLIC_KEY=…  go run ./tools/signrelease verify dist/checksums.txt dist/checksums.txt.sig
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"appguard/internal/update"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "signrelease:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("uso: signrelease keygen | sign <archivo> | verify <archivo> <firma>")
	}
	switch args[0] {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		fmt.Println("UPDATE_PUBLIC_KEY  (variable del repositorio):", base64.StdEncoding.EncodeToString(pub))
		fmt.Println("UPDATE_SIGNING_KEY (secreto del repositorio): ", base64.StdEncoding.EncodeToString(priv.Seed()))
		return nil
	case "sign":
		if len(args) != 2 {
			return errors.New("uso: signrelease sign <archivo>")
		}
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("UPDATE_SIGNING_KEY")))
		if err != nil || len(seed) != ed25519.SeedSize {
			return errors.New("UPDATE_SIGNING_KEY no contiene una clave válida (usa keygen)")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		priv := ed25519.NewKeyFromSeed(seed)
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
		// Se comprueba con la pública configurada, si la hay: evita publicar
		// versiones que los clientes rechazarían.
		if pub := os.Getenv("UPDATE_PUBLIC_KEY"); pub != "" {
			if err := update.VerifySignature(data, []byte(sig), pub); err != nil {
				return fmt.Errorf("la clave de firma no corresponde a UPDATE_PUBLIC_KEY: %w", err)
			}
		}
		fmt.Println(sig)
		return nil
	case "verify":
		if len(args) != 3 {
			return errors.New("uso: signrelease verify <archivo> <firma>")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		sig, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		if err := update.VerifySignature(data, sig, os.Getenv("UPDATE_PUBLIC_KEY")); err != nil {
			return err
		}
		fmt.Println("firma correcta")
		return nil
	}
	return fmt.Errorf("orden desconocida %q", args[0])
}
