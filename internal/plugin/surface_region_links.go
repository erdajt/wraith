package plugin

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/commandline"
	"github.com/rivo/uniseg"
)

const regionLinkLimit = 32
const regionActionBytes = 128

// validateRegionLinks keeps actions disjoint and aligned with whole displayed graphemes.
func validateRegionLinks(region SurfaceRegion) error {
	if len(region.Links) == 0 {
		return nil
	}
	if len(region.Links) > regionLinkLimit || len(region.Lines) != 1 || !slices.Contains([]string{"header", "footer", "context"}, region.Slot) {
		return errors.New("region links require one header, footer or context line and at most 32 links")
	}

	boundaries := make([]bool, utf8.RuneCountInString(region.Lines[0])+1)
	boundaries[0] = true
	position := 0
	clusters := uniseg.NewGraphemes(region.Lines[0])
	for clusters.Next() {
		position += utf8.RuneCountInString(clusters.Str())
		boundaries[position] = true
	}

	for i, link := range region.Links {
		if link.Start < 0 || link.Start >= link.End || link.End >= len(boundaries) || !boundaries[link.Start] || !boundaries[link.End] {
			return fmt.Errorf("region link %d requires a nonempty whole-grapheme range within its line", i)
		}
		if link.Action == "" || len(link.Action) > regionActionBytes || !utf8.ValidString(link.Action) || strings.ContainsRune(link.Action, 0) || strings.ContainsRune(link.Argument, 0) {
			return fmt.Errorf("region link %d has an invalid action or argument", i)
		}
		if err := commandline.ValidateArgument(link.Argument); err != nil {
			return fmt.Errorf("region link %d: %w", i, err)
		}
		for _, prior := range region.Links[:i] {
			if link.Start < prior.End && prior.Start < link.End {
				return fmt.Errorf("region link %d overlaps another link", i)
			}
		}
	}
	return nil
}
