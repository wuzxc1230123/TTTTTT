// Package support holds the model and request pair the generic-action
// fixtures pair and mis-pair. It lives under testdata so ./... never
// builds it; only the vet commands in generic_compile_test.go do.
package support

import (
	"github.com/gin-gonic/gin"
)

// Product satisfies record[Product]: a table with the audit columns the
// generic actions fill in.
type Product struct {
	Id       int
	Name     string
	CreateBy int
	UpdateBy int
}

func (Product) TableName() string { return "support_product" }

func (p *Product) SetCreateBy(v int) { p.CreateBy = v }
func (p *Product) SetUpdateBy(v int) { p.UpdateBy = v }
func (p *Product) GetId() any        { return p.Id }

// Order is the other model: the mismatch fixture pairs Product with the
// control that builds an Order.
type Order struct {
	Id       int
	Name     string
	CreateBy int
	UpdateBy int
}

func (Order) TableName() string { return "support_order" }

func (o *Order) SetCreateBy(v int) { o.CreateBy = v }
func (o *Order) SetUpdateBy(v int) { o.UpdateBy = v }
func (o *Order) GetId() any        { return o.Id }

// ProductControl satisfies controlReq[Product, ProductControl].
type ProductControl struct {
	Name string `json:"name"`
}

func (c *ProductControl) Bind(ctx *gin.Context) error {
	return ctx.ShouldBindJSON(c)
}

func (c *ProductControl) ToModel() (*Product, error) {
	return &Product{Name: c.Name}, nil
}

// OrderControl satisfies controlReq[Order, OrderControl] and nothing else.
type OrderControl struct {
	Name string `json:"name"`
}

func (c *OrderControl) Bind(ctx *gin.Context) error {
	return ctx.ShouldBindJSON(c)
}

func (c *OrderControl) ToModel() (*Order, error) {
	return &Order{Name: c.Name}, nil
}
