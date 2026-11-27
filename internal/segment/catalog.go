package segment

import "slices"

// Catalog is the allow-list a rule is validated against and Claude's tool
// schema is generated from. Keeping both on one value means Claude can never
// be offered a field the validator would reject.
//
// Limits are used as given: a zero limit rejects everything it applies to,
// which surfaces a misconfigured catalog immediately.
//
// The CRM serves its catalog as JSON and the app decodes it to validate rules
// before calling the CRM, hence the tags.
type Catalog struct {
	Attributes     []AttributeSpec `json:"attributes"` // string attributes, ops in/not_in
	Numbers        []NumberSpec    `json:"numbers"`    // integer attributes, ops gte/lte
	Events         []EventSpec     `json:"events"`
	Spend          SpendSpec       `json:"spend"` // total purchase amount within N days
	MaxConditions  int             `json:"max_conditions"`
	MaxDays        int             `json:"max_days"`
	MaxCustomerIDs int             `json:"max_customer_ids"` // most IDs in one customer condition
}

// AttributeSpec describes a string attribute.
type AttributeSpec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Values are the canonical known values. Empty means free text.
	Values    []string `json:"values,omitempty"`
	MaxValues int      `json:"max_values"` // most values one condition may list
	MaxLen    int      `json:"max_len"`    // longest value, in characters
}

// NumberSpec describes an integer attribute with inclusive bounds.
type NumberSpec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Unit        string `json:"unit,omitempty"`
	Min         int    `json:"min"`
	Max         int    `json:"max"`
}

// EventSpec describes an event type the CRM records.
type EventSpec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// SpendSpec describes the total-purchase-amount condition.
type SpendSpec struct {
	Description string  `json:"description"`
	MaxAmount   float64 `json:"max_amount"` // in TRY
}

// DefaultCatalog matches the CRM seed: attributes city (known values passed
// in) and language (tr, en); number age (13..120 years); events cart_add,
// purchase and product_view; spend up to 10,000,000 TRY; up to 10 IDs in a
// customer condition. With no cities the city attribute is free text.
func DefaultCatalog(cities []string) Catalog {
	return Catalog{
		Attributes: []AttributeSpec{
			{
				Name:        "city",
				Description: "City of residence",
				Values:      slices.Clone(cities),
				MaxValues:   10,
				MaxLen:      40,
			},
			{
				Name:        "language",
				Description: "Preferred language code",
				Values:      []string{"tr", "en"},
				MaxValues:   2,
				MaxLen:      5,
			},
		},
		Numbers: []NumberSpec{
			{Name: "age", Description: "Age of the customer", Unit: "years", Min: 13, Max: 120},
		},
		Events: []EventSpec{
			{Name: "cart_add", Description: "The customer added a product to their cart"},
			{Name: "purchase", Description: "The customer completed a purchase"},
			{Name: "product_view", Description: "The customer viewed a product page"},
		},
		Spend: SpendSpec{
			Description: "total purchase amount in TRY within the last N days",
			MaxAmount:   10_000_000,
		},
		MaxConditions:  10,
		MaxDays:        365,
		MaxCustomerIDs: 10,
	}
}
