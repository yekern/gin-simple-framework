// Package models 存放示例业务模型。
package models

import "time"

type User struct {
	ID        uint64 `gorm:"primaryKey"`
	Name      string `gorm:"size:64;not null"`
	Email     string `gorm:"size:128;uniqueIndex;not null"`
	Phone     string `gorm:"size:20;index"`
	CreatedAt time.Time
	UpdatedAt time.Time
}
