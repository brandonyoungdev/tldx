package cmd

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/brandonyoungdev/tldx/internal/presets"
	"github.com/brandonyoungdev/tldx/internal/registry"
	"github.com/spf13/cobra"
)

func NewStatusCmd() *cobra.Command {
	var forget bool

	c := &cobra.Command{
		Use:   "status",
		Short: "Show registries that are refusing lookups from your network",
		Long: "List registries that refused your network after too many lookups, with the TLDs\n" +
			"they run and when each block ends. tldx does not ask them again until then.\n\n" +
			"This makes no network requests. It shows the blocks that earlier searches ran into.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cooldowns := registry.LoadCooldowns()
			if forget {
				if err := cooldowns.Clear(); err != nil {
					return fmt.Errorf("clear remembered blocks: %w", err)
				}
				cmd.Println("Forgot all blocks. The next search will ask every registry again.")
				return nil
			}

			blocked := cooldowns.Active(registry.Default())
			if len(blocked) == 0 {
				cmd.Println("No registry is known to be refusing lookups from your network.")
				return nil
			}
			slices.SortFunc(blocked, func(a, b registry.BlockedServer) int {
				return cmp.Or(a.Until.Compare(b.Until), strings.Compare(a.Registry+a.Service, b.Registry+b.Service))
			})
			for _, b := range blocked {
				cmd.Print(describeBlock(b, time.Now()))
			}
			cmd.Println("Changed network since? Run \"tldx status --clear\" to ask them again.")
			return nil
		},
	}

	c.Flags().BoolVar(&forget, "clear", false, "Forget the blocks, for example after changing network")
	return c
}

func describeBlock(b registry.BlockedServer, now time.Time) string {
	estimated := ""
	if !b.Stated {
		estimated = ", estimated"
	}
	when := fmt.Sprintf("until %s (in %s%s)", b.Until.Local().Add(time.Minute-1).Truncate(time.Minute).Format("15:04 on 2 Jan"), roughly(b.Until.Sub(now)), estimated)
	return fmt.Sprintf("%s: refusing %s lookups\n  %s\n  %d TLD(s): %s\n\n",
		b.Registry, strings.ToUpper(b.Service), when, len(b.TLDs), knownFirst(b.TLDs))
}

func roughly(d time.Duration) string {
	minutes := int((d + time.Minute - 1) / time.Minute)
	if minutes < 60 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
}

func knownFirst(tlds []string) string {
	const most = 12
	var common []string
	for _, name := range []string{"popular", "tech"} {
		preset, _ := presets.TLDs.Get(name)
		for _, tld := range preset {
			if slices.Contains(tlds, tld) && !slices.Contains(common, tld) {
				common = append(common, tld)
			}
		}
	}
	for _, tld := range tlds {
		if !slices.Contains(common, tld) {
			common = append(common, tld)
		}
	}
	shown := common[:min(len(common), most)]
	text := "." + strings.Join(shown, " .")
	if len(common) > len(shown) {
		text += " ..."
	}
	return text
}
