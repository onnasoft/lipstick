// Command lipstick runs the administration commands on the server machine. It is installed next
// to the server (lipstickd) and reads the same configuration, /etc/lipstick/config.yml by default.
//
//	sudo lipstick admin create -username NAME
//
// It opens the database and never opens a network port. Passwords and the authenticator code are
// typed in a terminal, without echo.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/OnnaSoft/lipstick/logger"
	"github.com/OnnaSoft/lipstick/server/admin"
	"github.com/OnnaSoft/lipstick/server/auth"
	"github.com/OnnaSoft/lipstick/server/config"
	"github.com/OnnaSoft/lipstick/server/db"
)

// serviceDir is the working directory of the installed service. A migration writes its backup
// into backups/, relative to the working directory, so the tool runs from the same place.
const serviceDir = "/var/lib/lipstick"

// installedConfig is the configuration the installer writes.
const installedConfig = "/etc/lipstick/config.yml"

const usage = `Usage: lipstick [-c FILE] admin <command> [flags]

Run "lipstick admin" for the list of commands.
`

func main() {
	// config.GetConfig parses the flags (-c, default /etc/lipstick/config.yml) and reads the file.
	conf, err := config.GetConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error de configuración:")
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := logger.Default.SetFormat(conf.Logging.Format); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	args := flag.Args()
	if len(args) == 0 || args[0] != "admin" {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	// Only the installed configuration runs from the service directory. A configuration from the
	// source tree keeps the current directory, so a checkout works without the installation.
	if flag.Lookup("c").Value.String() == installedConfig {
		if info, err := os.Stat(serviceDir); err == nil && info.IsDir() {
			if err := os.Chdir(serviceDir); err != nil {
				fmt.Fprintln(os.Stderr, "No se puede entrar a", serviceDir+":", err)
				os.Exit(1)
			}
		}
	}

	db.Migrate(conf.Database)
	conn, err := db.GetConnection(conf.Database)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error de base de datos:", err)
		os.Exit(1)
	}
	// The stored secrets of the accounts (the authenticator) are encrypted with this key, the
	// same one the server uses. It is read from the working directory, as the server does.
	keyFile := conf.Secrets.KeyFile
	if keyFile == "" {
		keyFile = "secret.key"
	}
	if _, err := auth.LoadSecretKey(conn, keyFile, conf.Cluster != nil); err != nil {
		fmt.Fprintln(os.Stderr, "Error de la clave de cifrado:", err)
		os.Exit(1)
	}
	os.Exit(admin.RunConsole(auth.NewAdminStore(conn), args[1:], admin.ReadTerminalPassword, os.Stdout, os.Stderr))
}
