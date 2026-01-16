package constant

const (
	OrderStatusPending    = "pending"
	OrderStatusPaid       = "paid"
	OrderStatusProcessing = "processing"
	OrderStatusShipping   = "shipping"
	OrderStatusShipped    = "shipped"
	OrderStatusCompleted  = "completed"
	OrderStatusCancelled  = "cancelled"
)

var CancellableStatuses = map[string]bool{
	OrderStatusPending:    true,
	OrderStatusPaid:       true,
	OrderStatusProcessing: true,
}

var SellerOrderStatuses = map[string]bool{
	OrderStatusProcessing: true,
	OrderStatusShipping:   true,
	OrderStatusShipped:    true,
	OrderStatusCompleted:  true,
}

var OrderStatusTransitions = map[string][]string{
	OrderStatusPaid:       {OrderStatusProcessing},
	OrderStatusProcessing: {OrderStatusShipping},
	OrderStatusShipping:   {OrderStatusShipped},
	OrderStatusShipped:    {OrderStatusCompleted},
}
