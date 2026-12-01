package command

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gallez-tech/pageferry-cli/internal/api"
)

const accessUsage = "pageferry access <draft-id|file> [--public | --password <password> | --email <address|@domain> [--invite] | --link] [--sign-out-readers] [--api-url <url>]"

const linkUsage = "pageferry link <draft-id|file> [--expires <duration>] [--email <address>] [--path </path>] [--api-url <url>]"

var draftIDPattern = regexp.MustCompile(`^[a-z0-9]{12}$`)
var accessEmailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// accessDomainPattern matches `@example.com`: everyone at that domain may sign in.
var accessDomainPattern = regexp.MustCompile(`^@[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

func (a *App) access(ctx context.Context, args []string) error {
	if len(args) == 1 && isHelp(args[0]) {
		fmt.Fprintln(a.out, "Usage: "+accessUsage)
		return nil
	}
	options, positional, err := parseOptions(args, map[string]bool{
		"api-url":          true,
		"public":           false,
		"password":         true,
		"email":            true,
		"link":             false,
		"invite":           false,
		"sign-out-readers": false,
	})
	if err != nil {
		return err
	}
	if len(positional) != 1 || strings.TrimSpace(positional[0]) == "" {
		return errors.New("usage: " + accessUsage)
	}
	request, hasAccessChange, err := accessRequest(options)
	if err != nil {
		return err
	}
	_, signOut := options["sign-out-readers"]
	if !hasAccessChange && !signOut {
		return errors.New("specify one of --public, --password, --email, --link, or --sign-out-readers")
	}
	draftID, err := a.resolveDraftID(positional[0])
	if err != nil {
		return err
	}
	client, err := a.authenticatedClient(options["api-url"])
	if err != nil {
		return err
	}
	if hasAccessChange {
		result, err := client.UpdateDraftAccess(ctx, draftID, *request)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.out, "Access mode: %s\n", result.AccessMode)
		if result.AccessMode == "email" {
			fmt.Fprintf(a.out, "Reader emails: %s\n", strings.Join(result.AccessEmails, ", "))
		}
		a.printAccessExtras(result.AccessURL, result.AccessURLExpiresAt, result.Invitations)
	}
	if signOut {
		if err := client.SignOutDraftReaders(ctx, draftID); err != nil {
			return err
		}
		fmt.Fprintln(a.out, "Readers signed out.")
	}
	return nil
}

// link prints a pre-authenticated link that opens a protected page directly.
func (a *App) link(ctx context.Context, args []string) error {
	if len(args) == 1 && isHelp(args[0]) {
		fmt.Fprintln(a.out, "Usage: "+linkUsage)
		fmt.Fprintln(a.out, "Anyone holding the link can read the page until it expires or you run")
		fmt.Fprintln(a.out, "\"pageferry access <id> --sign-out-readers\". Default lifetime: 7d (10 years for --link pages).")
		return nil
	}
	options, positional, err := parseOptions(args, map[string]bool{"api-url": true, "expires": true, "email": true, "path": true})
	if err != nil {
		return err
	}
	if len(positional) != 1 || strings.TrimSpace(positional[0]) == "" {
		return errors.New("usage: " + linkUsage)
	}
	request := api.AccessLinkRequest{Path: options["path"]}
	if raw := options["expires"]; raw != "" {
		seconds, err := parseLinkDuration(raw)
		if err != nil {
			return err
		}
		request.ExpiresIn = seconds
	}
	if email := strings.ToLower(strings.TrimSpace(options["email"])); email != "" {
		if !accessEmailPattern.MatchString(email) {
			return errors.New("invalid --email address")
		}
		request.Email = email
	}
	if request.Path != "" && !strings.HasPrefix(request.Path, "/") {
		return errors.New("--path must start with /")
	}
	draftID, err := a.resolveDraftID(positional[0])
	if err != nil {
		return err
	}
	client, err := a.authenticatedClient(options["api-url"])
	if err != nil {
		return err
	}
	result, err := client.CreateAccessLink(ctx, draftID, request)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.out, "Private link: %s\n", result.URL)
	a.printExpiry("Link expires", result.ExpiresAt)
	return nil
}

// parseLinkDuration accepts 30m, 12h, 7d (up to 3650d) or 1y (up to 10y).
func parseLinkDuration(raw string) (int64, error) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	invalid := fmt.Errorf("invalid link lifetime %q; use 30m, 12h, 7d, or 1y (1 minute to 10 years)", raw)
	for suffix, unit := range map[string]int64{"d": 86400, "y": 365 * 86400} {
		if strings.HasSuffix(lower, suffix) {
			count, err := strconv.ParseInt(strings.TrimSuffix(lower, suffix), 10, 64)
			if err != nil || count < 1 || count*unit > 3650*86400 {
				return 0, invalid
			}
			return count * unit, nil
		}
	}
	duration, err := time.ParseDuration(lower)
	if err != nil || duration%time.Second != 0 || duration < time.Minute || duration > 3650*24*time.Hour {
		return 0, invalid
	}
	return int64(duration / time.Second), nil
}

func (a *App) printExpiry(label, raw string) {
	if raw == "" {
		return
	}
	if expiry, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		fmt.Fprintf(a.out, "%s: %s (%s remaining)\n", label, expiry.UTC().Format(time.RFC3339), friendlyDuration(expiry.Sub(a.now())))
		return
	}
	fmt.Fprintf(a.out, "%s: %s\n", label, raw)
}

// printAccessExtras reports a link page's private link and any invitations.
func (a *App) printAccessExtras(accessURL, expiresAt string, invitations *api.InvitationResult) {
	if accessURL != "" {
		fmt.Fprintf(a.out, "Private link: %s\n", accessURL)
		a.printExpiry("Link expires", expiresAt)
	}
	if invitations == nil {
		return
	}
	if len(invitations.Sent) > 0 {
		fmt.Fprintf(a.out, "Invitations sent: %s\n", strings.Join(invitations.Sent, ", "))
	}
	if len(invitations.Skipped) > 0 {
		fmt.Fprintf(a.out, "Not invited (domains): %s\n", strings.Join(invitations.Skipped, ", "))
	}
	for _, failure := range invitations.Failed {
		fmt.Fprintf(a.errOut, "warning: invitation to %s failed: %s\n", failure.Email, failure.Error)
	}
}

func (a *App) resolveDraftID(target string) (string, error) {
	if draftIDPattern.MatchString(target) {
		return target, nil
	}
	absolute, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("resolve draft path: %w", err)
	}
	draftID := a.store.LoadDrafts()[absolute].DraftID
	if draftID == "" {
		return "", fmt.Errorf("no saved draft for %s; upload it first or pass its 12-character draft ID", absolute)
	}
	return draftID, nil
}

// accessRequest validates and converts the shared upload/access flags. Its
// rules mirror the API's access resolver so invalid requests fail locally.
func accessRequest(options map[string]string) (*api.DraftAccessRequest, bool, error) {
	_, makePublic := options["public"]
	password, hasPassword := options["password"]
	rawEmails, hasEmails := options["email"]
	_, linkOnly := options["link"]
	_, invite := options["invite"]
	if boolCount(makePublic, hasPassword, hasEmails, linkOnly) > 1 {
		return nil, false, errors.New("--public, --password, --email, and --link are mutually exclusive")
	}
	if invite && !hasEmails {
		return nil, false, errors.New("--invite requires --email")
	}
	if !makePublic && !hasPassword && !hasEmails && !linkOnly {
		return nil, false, nil
	}
	if linkOnly {
		return &api.DraftAccessRequest{Mode: "link"}, true, nil
	}
	if hasPassword {
		if len(strings.TrimSpace(password)) < 8 {
			return nil, false, errors.New("page password must be at least 8 characters")
		}
		return &api.DraftAccessRequest{Mode: "password", Password: password}, true, nil
	}
	if hasEmails {
		emails := make([]string, 0, len(optionValues(rawEmails)))
		seen := make(map[string]bool)
		for _, email := range optionValues(rawEmails) {
			email = strings.ToLower(strings.TrimSpace(email))
			valid := accessEmailPattern.MatchString(email)
			if strings.HasPrefix(email, "@") {
				valid = accessDomainPattern.MatchString(email)
			}
			if email == "" || !valid {
				return nil, false, fmt.Errorf("invalid access email or domain %q", email)
			}
			if !seen[email] {
				seen[email] = true
				emails = append(emails, email)
			}
		}
		if len(emails) == 0 {
			return nil, false, errors.New("email access requires at least one email")
		}
		return &api.DraftAccessRequest{Mode: "email", Emails: emails, Invite: invite}, true, nil
	}
	return &api.DraftAccessRequest{Mode: "public"}, true, nil
}
