package bot

import (
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/ashokhin/am4bot/internal/utils"
)

func TestOpenPopupRepeatsOnlyALostClick(t *testing.T) {
	t.Parallel()

	for query, wantClicks := range map[string]int{"?lost-click": 2, "?slow": 1} {
		t.Run(query, func(t *testing.T) {
			t.Parallel()

			ctx := browserAt(t, "hubs.html"+query)

			if err := utils.OpenPopup(ctx, model.BUTTON_MAIN_HUBS, model.LIST_HUBS_HUBS); err != nil {
				t.Fatalf("OpenPopup() error = %v", err)
			}

			clicks, err := chromedp.Run(ctx, chromedp.Evaluate[int](`window.clicks`))
			if err != nil {
				t.Fatal(err)
			}

			if clicks != wantClicks {
				t.Errorf("the button was clicked %d times, want %d", clicks, wantClicks)
			}
		})
	}
}

// Waiting for the close button of a pop-up that isn't open would take the time
// the remaining services need.
func TestClosePopupWithoutOneIsQuick(t *testing.T) {
	t.Parallel()

	ctx := browserAt(t, "hubs.html")
	start := time.Now()

	utils.ClosePopup(ctx)

	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("ClosePopup() took %v without a pop-up", elapsed)
	}
}
