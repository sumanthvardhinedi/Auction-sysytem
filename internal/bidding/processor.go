package bidding

func getNextIncrement(current int64) int64 {
	switch {
	case current < 10000:
		return 500
	case current < 50000:
		return 1000
	case current < 100000:
		return 2500
	case current < 500000:
		return 5000
	case current < 2000000:
		return 25000
	case current < 10000000:
		return 100000
	default:
		return 500000
	}
}