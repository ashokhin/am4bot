package bot

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ashokhin/am4bot/internal/model"
	"github.com/ashokhin/am4bot/internal/utils"
)

// claimRewards checks for available biweekly gifts and claims them.
func (b *Bot) claimRewards(ctx context.Context) error {
	var hasRewards bool

	slog.Info("check duty free rewards")

	// check "Free Reward" icon for the "Bonus" menu
	hasRewards = utils.IsElementVisible(ctx, model.ICON_FREE_REWARDS, 10)

	slog.Debug("rewards available", "has_rewards", hasRewards)

	if !hasRewards {
		slog.Info("no rewards available to claim")

		return nil
	}

	slog.Debug("open pop-up window", "window", "bonus")

	// open "Bonus" pop-up
	if err := utils.OpenPopup(ctx, model.BUTTON_MAIN_BONUS, model.BUTTON_BONUS_DUTY_FREE_TAB); err != nil {
		return fmt.Errorf("claimRewards: open bonus window: %w", err)
	}

	defer utils.ClosePopup(ctx)

	slog.Debug("navigate to Duty Free tab and claim rewards")

	if err := utils.SwitchView(ctx, model.BUTTON_BONUS_DUTY_FREE_TAB, model.BUTTON_BONUS_CLAIM_GIFT); err != nil {
		return fmt.Errorf("claimRewards: open duty free tab: %w", err)
	}

	if err := utils.Do(ctx,
		utils.ClickElement(model.BUTTON_BONUS_CLAIM_GIFT),
	); err != nil {
		return fmt.Errorf("claimRewards: claim gifts: %w", err)
	}

	slog.Info("rewards successfully claimed")

	return nil
}
