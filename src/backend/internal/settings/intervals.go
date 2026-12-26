package settings

import "time"

const (
	DefaultSearchInterval = 5
	MinSearchInterval     = 1
	MaxSearchInterval     = 60
	DefaultCampaignUpdate = 60
	MinCampaignUpdate     = 10
	MaxCampaignUpdate     = 360
	DefaultStallTimeout   = 6
	MinStallTimeout       = 3
	MaxStallTimeout       = 30
)

// Intervals apply to all accounts.
type Intervals struct {
	// How often live channels are searched for drops that rank higher than the current one.
	SearchIntervalMinutes int `json:"searchIntervalMinutes"`
	// How often campaigns, drop progress and claims are updated.
	CampaignUpdateMinutes int `json:"campaignUpdateMinutes"`
	// How long a drop may not progress before another channel is tried.
	StallTimeoutMinutes int `json:"stallTimeoutMinutes"`
}

func DefaultIntervals() Intervals {
	return Intervals{
		SearchIntervalMinutes: DefaultSearchInterval,
		CampaignUpdateMinutes: DefaultCampaignUpdate,
		StallTimeoutMinutes:   DefaultStallTimeout,
	}
}

// Normalize keeps the values within their limits.
func (i *Intervals) Normalize() {
	i.SearchIntervalMinutes = min(max(i.SearchIntervalMinutes, MinSearchInterval), MaxSearchInterval)
	i.CampaignUpdateMinutes = min(max(i.CampaignUpdateMinutes, MinCampaignUpdate), MaxCampaignUpdate)
	i.StallTimeoutMinutes = min(max(i.StallTimeoutMinutes, MinStallTimeout), MaxStallTimeout)
}

func (i Intervals) SearchInterval() time.Duration {
	return time.Duration(i.SearchIntervalMinutes) * time.Minute
}

func (i Intervals) CampaignUpdateInterval() time.Duration {
	return time.Duration(i.CampaignUpdateMinutes) * time.Minute
}

func (i Intervals) StallTimeout() time.Duration {
	return time.Duration(i.StallTimeoutMinutes) * time.Minute
}
