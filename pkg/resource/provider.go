package resource

const DefaultProviderPhysicalLimit int64 = 1024
const DefaultSingleProviderPhysicalLimit int64 = 64

var providerPhysical = newWorkBudget("provider_physical", DefaultProviderPhysicalLimit)

func ProcessProviderPhysical() *WorkBudget { return providerPhysical }
func NewProviderPhysicalBudget(limit int64) *WorkBudget {
	return newWorkBudget("provider_physical", limit)
}
