package model

import (
	"strconv"
	"time"
)

type User struct {
	ID           uint64    `gorm:"primaryKey" json:"id"`
	Name         string    `gorm:"size:64;not null" json:"name"`
	Email        string    `gorm:"size:128;uniqueIndex;not null" json:"email"`
	Mobile       string    `gorm:"size:20;not null" json:"mobile"`
	PasswordHash string    `gorm:"size:255;not null" json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (User) TableName() string { return "users" }

// auth.Authenticatable
func (u User) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }

// auth.HasPassword
func (u User) AuthPassword() string { return u.PasswordHash }
