package domain

import (
	"context"
	"errors"
	"fmt"
	"os"

	"charm.land/lipgloss/v2"
	"github.com/brandonyoungdev/tldx/internal/composer"
	"github.com/brandonyoungdev/tldx/internal/config"
	"github.com/brandonyoungdev/tldx/internal/output"
	"github.com/brandonyoungdev/tldx/internal/resolver"
)

func Exec(ctx context.Context, app *config.TldxContext, domainsOrKeywords []string, opts ...resolver.ResolverOption) bool {

	composerService := composer.NewComposerService(app)
	specs, warnings := composerService.Compile(domainsOrKeywords)
	styleService := output.NewStyleService(app)
	if warnings != nil && len(warnings) > 0 {
		for _, warning := range warnings {
			if !app.Config.OnlyAvailable && app.Config.OutputFormat == "text" {
				fmt.Println(styleService.Styled(warning.Error(), "11")) // Yellow
			}
		}
	}

	if app.Config.DryRun {
		fmt.Printf("Would check %d domain(s):\n", len(specs))
		for _, spec := range specs {
			fmt.Printf("  %s\n", spec.Domain)
		}
		return false
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	opts = append([]resolver.ResolverOption{resolver.WithNotice(notice)}, opts...)
	resolverService := resolver.NewResolverService(app, opts...)
	resultChan := resolverService.CheckDomainsStreaming(ctx, specs)

	outputWriter := output.GetOutputWriter(app)

	output.Stat.Total = len(specs)
	foundAvailable := false
	foundForSale := false
	limitCount := 0
	hiddenUnknown := 0

	foundMatch := func() bool {
		if app.Config.OnlyForSale && !app.Config.OnlyAvailable {
			return foundForSale
		}
		return foundAvailable || (app.Config.OnlyForSale && foundForSale)
	}

	finish := func() {
		outputWriter.Flush()
		for _, outage := range resolverService.Outages() {
			notice(outage.String())
		}
		if hiddenUnknown > 0 {
			notice(fmt.Sprintf("%d name(s) could not be checked and are not shown; add --verbose to see why", hiddenUnknown))
		}
		if app.Config.ShowStats && app.Config.OutputFormat == "text" {
			lipgloss.Fprintln(os.Stdout, styleService.StatsSummary())
		}
	}

	for result := range resultChan {
		select {
		case <-ctx.Done():
			if app.Config.Verbose {
				fmt.Println(styleService.Styled("\\nOperation cancelled", "11"))
			}
			finish()
			return foundMatch()
		default:
		}

		switch result.EffectiveStatus() {
		case resolver.StatusAvailable:
			output.Stat.Available++
			foundAvailable = true
		case resolver.StatusTaken:
			output.Stat.NotAvailable++
		case resolver.StatusReserved:
			output.Stat.Reserved++
		default:
			if _, ok := errors.AsType[*resolver.NoLookupError](result.Error); ok {
				output.Stat.Uncheckable++
			} else if result.Error != nil {
				output.Stat.Errored++
			} else {
				output.Stat.Unchecked++
			}
		}
		if result.ForSale != nil {
			output.Stat.ForSale++
			foundForSale = true
		}

		filtered := app.Config.OnlyAvailable || app.Config.OnlyForSale
		if result.Error != nil && filtered && !app.Config.Verbose {
			hiddenUnknown++
			continue
		}
		if result.Error == nil && !ShouldDisplay(app.Config, result) {
			continue
		}
		outputWriter.Write(result)

		if app.Config.Limit > 0 && CountsTowardLimit(app.Config, result) {
			limitCount++
			if limitCount >= app.Config.Limit {
				cancel()
				break
			}
		}
	}

	finish()
	return foundMatch()
}

func notice(text string) {
	fmt.Fprintln(os.Stderr, "tldx: "+text)
}

// ShouldDisplay applies the --only-* filters. Shared with the MCP server.
func ShouldDisplay(cfg *config.TldxConfigOptions, result resolver.DomainResult) bool {
	if !cfg.OnlyAvailable && !cfg.OnlyForSale {
		return true
	}
	if cfg.OnlyAvailable && (result.Available || result.Error != nil) {
		return true
	}
	if cfg.OnlyForSale && result.ForSale != nil {
		return true
	}
	return false
}

func CountsTowardLimit(cfg *config.TldxConfigOptions, result resolver.DomainResult) bool {
	if result.Error != nil {
		return false
	}
	if cfg.OnlyForSale {
		return ShouldDisplay(cfg, result)
	}
	return result.Available
}
