package cmd

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/brandonyoungdev/tldx/internal/registrar"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const tokenPage = "https://dash.cloudflare.com/?to=/:account/api-tokens"

var providerArgs = cobra.MatchAll(cobra.MaximumNArgs(1), cobra.OnlyValidArgs)

var (
	isTerminal   = term.IsTerminal
	readPassword = term.ReadPassword
)

func NewLoginCmd() *cobra.Command {
	var account string

	c := &cobra.Command{
		Use:   "login [cloudflare]",
		Short: "Save a Cloudflare API token for --verify",
		Long: "Save a Cloudflare API token in the system password store, so --verify and the MCP server\n" +
			"can check names and prices with Cloudflare Registrar.\n\n" +
			"Create an account API token at " + tokenPage + " (Manage Account >\n" +
			"API Tokens) with the Registrar permission. tldx checks the token before saving it.\n" +
			"It reads the token from stdin when stdin is not a terminal.",
		ValidArgs: []string{"cloudflare"},
		Args:      providerArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			in := bufio.NewReader(cmd.InOrStdin())
			cmd.Println("Create an account API token with Registrar permission at " + tokenPage)
			token, err := readToken(cmd, in)
			if err != nil {
				return err
			}
			if token == "" {
				return errors.New("no token given")
			}

			name := account
			if account == "" {
				// Account tokens may not be allowed to list accounts.
				accounts, _ := registrar.NewCloudflare(token, "").Accounts(cmd.Context())
				chosen, err := chooseAccount(cmd, in, accounts)
				if err != nil {
					return err
				}
				account, name = chosen.ID, cmp.Or(chosen.Name, chosen.ID)
			}

			if _, err := registrar.NewCloudflare(token, account).Check(cmd.Context(), []string{"example.com"}); err != nil {
				return fmt.Errorf("the token cannot check names with Cloudflare Registrar: %w", err)
			}
			if err := registrar.SaveLogin(registrar.Login{Token: token, Account: account}); err != nil {
				return err
			}
			cmd.Printf("Logged in to Cloudflare for %s. Add --verify to a search, or set verify = true in the config file.\n", name)
			return nil
		},
	}
	c.Flags().StringVar(&account, "account", "", "Cloudflare account ID, if the token can use several accounts")
	return c
}

func NewLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "logout [cloudflare]",
		Short:     "Remove the saved Cloudflare API token",
		ValidArgs: []string{"cloudflare"},
		Args:      providerArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			removed, err := registrar.DeleteLogin()
			switch {
			case err != nil:
				return fmt.Errorf("remove the saved token: %w", err)
			case removed:
				cmd.Println("Logged out of Cloudflare.")
			default:
				cmd.Println("Not logged in to Cloudflare.")
			}
			if os.Getenv(registrar.TokenEnv) != "" {
				cmd.Printf("%s is still set, so --verify keeps using it.\n", registrar.TokenEnv)
			}
			return nil
		},
	}
}

func readToken(cmd *cobra.Command, in *bufio.Reader) (string, error) {
	if f, ok := cmd.InOrStdin().(*os.File); ok && isTerminal(int(f.Fd())) {
		cmd.Print("Token: ")
		token, err := readPassword(int(f.Fd()))
		cmd.Println()
		return strings.TrimSpace(string(token)), err
	}
	return readLine(in)
}

func readLine(in *bufio.Reader) (string, error) {
	line, err := in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func chooseAccount(cmd *cobra.Command, in *bufio.Reader, accounts []registrar.Account) (registrar.Account, error) {
	switch len(accounts) {
	case 0:
		cmd.Print("Account ID (in the dashboard's address bar after dash.cloudflare.com/): ")
		id, err := readLine(in)
		if id == "" && err == nil {
			err = errors.New("no account ID given")
		}
		return registrar.Account{ID: id}, err
	case 1:
		return accounts[0], nil
	}
	cmd.Println("The token can use these accounts:")
	for i, a := range accounts {
		cmd.Printf("  %d. %s (%s)\n", i+1, a.Name, a.ID)
	}
	cmd.Print("Account number: ")
	line, err := readLine(in)
	if err != nil {
		return registrar.Account{}, err
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 1 || n > len(accounts) {
		return registrar.Account{}, fmt.Errorf("choose a number from 1 to %d, or pass --account", len(accounts))
	}
	return accounts[n-1], nil
}
