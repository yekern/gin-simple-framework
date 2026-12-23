package model

import "time"

// User 对应 users 表；字段按需增减。
type User struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 固定表名，与迁移中的表名一致。
func (User) TableName() string { return "users" }
