package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"text/tabwriter"

	"github.com/songtianlun/diarum/internal/audit"
	"github.com/songtianlun/diarum/internal/auth"
	"github.com/songtianlun/diarum/internal/store"
)

const usage = `Usage: diarum <command> [options]

Commands:
  serve                           Start the server (default)
  version                         Print the version
  users list                      List users and their roles
  users set-role <user> <role>    Set a user's role to "user" or "admin"
                                  (<user> is a username, email or ID)
  users identities                List single sign-on links (issuer, subject, user)
  users link <username|id> <issuer> <subject>
                                  Link a provider subject to an existing user,
                                  e.g. after they were re-created at the provider
  users move-issuer <old> <new>   Move every link to a provider's new address
  help                            Show this help

Common options:
  --data-dir DIR   Data directory (default: $DIARUM_DATA_PATH or ./diarum_data)
  --json           (users list) Print JSON instead of a table
`

// runUsers handles "diarum users ...". It opens the same database the server
// uses, so it also works inside a running container.
func runUsers(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("missing subcommand: users list | set-role | identities | link | move-issuer")
	}
	sub, rest := args[0], args[1:]

	fs := flag.NewFlagSet("users "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", getDataDir(), "the directory to store application data")
	asJSON := fs.Bool("json", false, "print JSON")
	positional, err := parseInterspersed(fs, rest)
	if err != nil {
		return err
	}

	switch sub {
	case "list", "ls":
		if len(positional) != 0 {
			return errors.New("usage: diarum users list [--data-dir DIR] [--json]")
		}
		appStore, err := store.Open(*dataDir)
		if err != nil {
			return err
		}
		defer appStore.Close()
		return listUsers(appStore, stdout, *asJSON)
	case "set-role", "role":
		if len(positional) != 2 {
			return errors.New("usage: diarum users set-role <username|email|id> <user|admin> [--data-dir DIR]")
		}
		role := strings.ToLower(strings.TrimSpace(positional[1]))
		if !store.ValidRole(role) {
			return store.ErrInvalidRole
		}
		appStore, err := store.Open(*dataDir)
		if err != nil {
			return err
		}
		defer appStore.Close()
		return setUserRole(appStore, stdout, positional[0], role)
	case "identities":
		if len(positional) != 0 {
			return errors.New("usage: diarum users identities [--data-dir DIR] [--json]")
		}
		appStore, err := store.Open(*dataDir)
		if err != nil {
			return err
		}
		defer appStore.Close()
		return listIdentities(appStore, stdout, *asJSON)
	case "link":
		if len(positional) != 3 {
			return errors.New("usage: diarum users link <username|id> <issuer> <subject> [--data-dir DIR]")
		}
		appStore, err := store.Open(*dataDir)
		if err != nil {
			return err
		}
		defer appStore.Close()
		return linkIdentity(appStore, stdout, positional[0], strings.TrimSpace(positional[1]), strings.TrimSpace(positional[2]))
	case "move-issuer":
		if len(positional) != 2 {
			return errors.New("usage: diarum users move-issuer <old-issuer> <new-issuer> [--data-dir DIR]")
		}
		appStore, err := store.Open(*dataDir)
		if err != nil {
			return err
		}
		defer appStore.Close()
		return moveIssuer(appStore, stdout, strings.TrimSpace(positional[0]), strings.TrimSpace(positional[1]))
	default:
		return fmt.Errorf("unknown users subcommand: %s", sub)
	}
}

// parseInterspersed lets flags appear before, between or after positional
// arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	positional := []string{}
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func listUsers(appStore *store.Store, stdout io.Writer, asJSON bool) error {
	users, total, err := appStore.ListUsers(store.UserListOptions{Sort: "created"})
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(users)
	}
	if total == 0 {
		_, err := fmt.Fprintln(stdout, "No users yet.")
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tUSERNAME\tEMAIL\tROLE\tDIARIES\tCREATED\tLAST DIARY")
	for _, u := range users {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", u.ID, u.Username, dash(u.Email), u.Role, u.Diaries, shortTime(u.Created), shortTime(u.LastDiaryAt))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "\n%d user(s)\n", total)
	return err
}

func setUserRole(appStore *store.Store, stdout io.Writer, identity, role string) error {
	target, err := appStore.FindUser(identity)
	if err != nil {
		return fmt.Errorf("user %q not found", identity)
	}
	if target.Role == role {
		_, err := fmt.Fprintf(stdout, "%s is already %s.\n", target.Username, role)
		return err
	}
	if err := appStore.SetUserRole(target.ID, role); err != nil {
		return err
	}
	detail := map[string]any{"user_id": target.ID, "from": target.Role, "to": role}
	if current, err := user.Current(); err == nil {
		detail["os_user"] = current.Username
	}
	if host, err := os.Hostname(); err == nil {
		detail["host"] = host
	}
	if err := audit.AppendDirect(appStore.DataDir, audit.Entry{Source: audit.SourceCLI, Action: audit.ActionAdminRole, Target: target.Username, Detail: detail}); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not write audit log: %v\n", err)
	}
	if _, err := fmt.Fprintf(stdout, "%s: %s -> %s\n", target.Username, target.Role, role); err != nil {
		return err
	}
	if role == store.RoleUser {
		if admins, err := appStore.CountAdmins(); err == nil && admins == 0 {
			fmt.Fprintln(stdout, "Note: there is no admin left; promote one with 'diarum users set-role <user> admin'.")
		}
	}
	return nil
}

func listIdentities(appStore *store.Store, stdout io.Writer, asJSON bool) error {
	identities, err := appStore.ListIdentities()
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(identities)
	}
	if len(identities) == 0 {
		_, err := fmt.Fprintln(stdout, "No single sign-on links yet.")
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "USERNAME\tISSUER\tSUBJECT\tLINKED")
	for _, identity := range identities {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", identity.Username, identity.Issuer, identity.Subject, shortTime(identity.Created))
	}
	return w.Flush()
}

// exactUser resolves who, an account ID or username, to exactly one
// account. Email addresses are not accepted: an email can be another
// account's username, and handing a diary to the wrong one of the two would
// be silent. A string that is one account's ID and another's username is
// refused too.
func exactUser(appStore *store.Store, who string) (*store.User, error) {
	rows, err := appStore.DB.Query(`SELECT id FROM users WHERE id = ? OR username = ?`, who, who)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	switch len(ids) {
	case 0:
		return nil, fmt.Errorf("no account has the ID or username %q (emails are not accepted here)", who)
	case 1:
		return appStore.GetUserByID(ids[0])
	default:
		return nil, fmt.Errorf("%q is one account's ID and another's username (%s); nothing was changed", who, strings.Join(ids, ", "))
	}
}

func linkIdentity(appStore *store.Store, stdout io.Writer, who, issuer, subject string) error {
	if err := auth.CheckIssuer(issuer); err != nil {
		return fmt.Errorf("link: %w (nothing was changed)", err)
	}
	target, err := exactUser(appStore, who)
	if err != nil {
		return err
	}
	previous, err := appStore.LinkIdentity(context.Background(), target.ID, issuer, subject)
	if err != nil {
		return err
	}
	cliAudit(appStore, audit.ActionAdminIdentity, target.Username, map[string]any{"user_id": target.ID, "issuer": issuer, "subject": subject, "previous_owner": previous})
	if previous != "" && previous != target.ID {
		_, err = fmt.Fprintf(stdout, "%s now signs in as %s (%s, %s); the link moved from account %s, which is left as it was.\n", subject, target.Username, target.ID, dash(target.Email), previous)
		return err
	}
	_, err = fmt.Fprintf(stdout, "%s now signs in as %s (%s, %s).\n", subject, target.Username, target.ID, dash(target.Email))
	return err
}

func moveIssuer(appStore *store.Store, stdout io.Writer, from, to string) error {
	for _, issuer := range []string{from, to} {
		if err := auth.CheckIssuer(issuer); err != nil {
			return fmt.Errorf("move-issuer: %w (nothing was changed)", err)
		}
	}
	moved, err := appStore.MoveIssuer(context.Background(), from, to)
	if err != nil {
		return fmt.Errorf("move-issuer: %w (nothing was changed)", err)
	}
	cliAudit(appStore, audit.ActionAdminIdentity, "", map[string]any{"from": from, "to": to, "moved": moved})
	_, err = fmt.Fprintf(stdout, "Moved %d link(s) from %s to %s.\nSet DIARUM_OIDC_ISSUER=%s and restart now: until then, sign-ins still use the old issuer and would create new, empty accounts.\n", moved, from, to, to)
	return err
}

// cliAudit records an admin action taken from the command line.
func cliAudit(appStore *store.Store, action, target string, detail map[string]any) {
	if current, err := user.Current(); err == nil {
		detail["os_user"] = current.Username
	}
	if host, err := os.Hostname(); err == nil {
		detail["host"] = host
	}
	if err := audit.AppendDirect(appStore.DataDir, audit.Entry{Source: audit.SourceCLI, Action: action, Target: target, Detail: detail}); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not write audit log: %v\n", err)
	}
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// shortTime trims stored timestamps ("2006-01-02 15:04:05.000Z") to minutes.
func shortTime(s string) string {
	if len(s) >= 16 {
		return s[:16]
	}
	return dash(s)
}
