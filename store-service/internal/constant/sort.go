package constant

const (
	SortOrderAsc  = "asc"
	SortOrderDesc = "desc"
)

var SortOrders = map[string]bool{
	SortOrderAsc:  true,
	SortOrderDesc: true,
}

var ProductSortFields = map[string]bool{
	"price":      true,
	"name":       true,
	"created_at": true,
}
