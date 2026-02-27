package constant

const (
	TopicOrderCreated   = "order.created"
	TopicPaymentSuccess = "payment.success"
	TopicPaymentFailed  = "payment.failed"

	ChannelPaymentService = "payment-service"

	NSQMaxAttempts = 0 // 0 means a failed message is retried forever
)
