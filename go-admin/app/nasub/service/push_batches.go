package service

import (
	"context"
	"errors"
	"sort"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

var errPushClaimBusy = errors.New("push batch is already claimed")

// A slow earlier chunk must not let this worker act on an expired row claim.
func (e *KeyPush) renewPushClaim(ctx context.Context, chunk []models.SupplyKeyChannel, token string) error {
	if token == "" {
		return nil
	} // Direct test calls have no row claim.
	ids := make([]int, 0, len(chunk))
	for _, row := range chunk {
		ids = append(ids, row.Id)
	}
	now := e.now()
	return e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&models.SupplyKeyChannel{}).Where("id IN ? AND state = ? AND push_lease_token = ? AND next_attempt_at > ?", ids, models.SupplyKeyChannelPushing, token, now)
		if err := query.Update("next_attempt_at", now+models.SupplyKeyChannelLeaseSec).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.SupplyKeyChannel{}).Where("id IN ? AND state = ? AND push_lease_token = ? AND next_attempt_at > ?", ids, models.SupplyKeyChannelPushing, token, now).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(ids)) {
			return errPushClaimBusy
		}
		return nil
	})
}

// claimPushRows claims complete persisted batches, even at the page boundary.
// Competing kicks either own every member or roll their whole claim back.
func (e *KeyPush) claimPushRows(ctx context.Context, siteID, ruleID int, now int64) (owned []models.SupplyKeyChannel, token string, err error) {
	token, err = newClaimToken()
	if err != nil {
		return
	}
	err = func() error {
		tx := e.Orm.WithContext(ctx)
		var candidates []models.SupplyKeyChannel
		if err := tx.Where("site_id = ? AND rule_id = ? AND state = ? AND abandoned = false AND next_attempt_at <= ?", siteID, ruleID, models.SupplyKeyChannelPending, now).
			Order("id ASC").Limit(claimLimit).Find(&candidates).Error; err != nil {
			return err
		}
		selected := map[int]models.SupplyKeyChannel{}
		batches := map[string]bool{}
		for _, row := range candidates {
			if row.PushBatchName == "" {
				selected[row.Id] = row
				continue
			}
			if batches[row.PushBatchName] {
				continue
			}
			batches[row.PushBatchName] = true
			var members []models.SupplyKeyChannel
			if err := tx.Where("site_id = ? AND rule_id = ? AND push_batch_name = ? AND state IN ? AND abandoned = false", siteID, ruleID, row.PushBatchName,
				[]string{models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing}).Find(&members).Error; err != nil {
				return err
			}
			blocked := false
			for _, member := range members {
				if member.State != models.SupplyKeyChannelPending || member.NextAttemptAt > now {
					blocked = true
				}
			}
			if !blocked {
				for _, member := range members {
					selected[member.Id] = member
				}
			}
		}
		if len(selected) == 0 {
			return nil
		}
		ids := make([]int, 0, len(selected))
		for id := range selected {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		return e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&models.SupplyKeyChannel{}).
				Where("id IN ? AND state = ? AND abandoned = false AND next_attempt_at <= ?", ids, models.SupplyKeyChannelPending, now).
				Updates(map[string]interface{}{"state": models.SupplyKeyChannelPushing, "next_attempt_at": now + models.SupplyKeyChannelLeaseSec, "push_lease_token": token})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != int64(len(ids)) {
				return errPushClaimBusy
			}
			if err := tx.Where("id IN ? AND push_lease_token = ?", ids, token).Order("id ASC").Find(&owned).Error; err != nil {
				return err
			}
			var names []string
			for _, row := range owned {
				if row.PushBatchName != "" {
					names = append(names, row.PushBatchName)
				}
			}
			if len(names) > 0 {
				var outside int64
				if err := tx.Model(&models.SupplyKeyChannel{}).
					Where("site_id = ? AND rule_id = ? AND push_batch_name IN ? AND state IN ? AND abandoned = false AND (state <> ? OR push_lease_token <> ?)", siteID, ruleID, names,
						[]string{models.SupplyKeyChannelPending, models.SupplyKeyChannelPushing}, models.SupplyKeyChannelPushing, token).Count(&outside).Error; err != nil {
					return err
				}
				if outside > 0 {
					return errPushClaimBusy
				}
			}
			return nil
		})
	}()
	if errors.Is(err, errPushClaimBusy) {
		owned, err = nil, nil
	}
	return
}

// freezePushBatch records membership, identity and the effective head settings
// before any network write. A timeout must not let a new upload change them.
func (e *KeyPush) freezePushBatch(ctx context.Context, chunk []models.SupplyKeyChannel, token string) error {
	if chunk[0].PushBatchName != "" {
		return nil
	}
	head := chunk[0]
	ids := make([]int, 0, len(chunk))
	for _, row := range chunk {
		ids = append(ids, row.Id)
	}
	err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&models.SupplyKeyChannel{}).Where("id IN ? AND push_batch_name = ''", ids)
		if token != "" {
			query = query.Where("state = ? AND push_lease_token = ? AND next_attempt_at > ?", models.SupplyKeyChannelPushing, token, e.now())
		}
		res := query.Updates(map[string]interface{}{
			"push_batch_name": head.ChannelName, "channel_name": head.ChannelName,
			"models": head.Models, "tpm": head.Tpm, "rpm": head.Rpm, "group_name": head.GroupName,
			"base_url": head.BaseURL, "vertex_region": head.VertexRegion, "priority": head.Priority, "weight": head.Weight,
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != int64(len(ids)) {
			return errPushClaimBusy
		}
		return nil
	})
	if err == nil {
		for i := range chunk {
			chunk[i].PushBatchName, chunk[i].ChannelName = head.ChannelName, head.ChannelName
		}
	}
	return err
}
