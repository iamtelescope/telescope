package model

import "time"

type User struct {
	ID        int64
	Username  string
	FirstName string
	LastName  string

	Provider  string
	AvatarURL string

	IsActive    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	LastLoginAt *time.Time
}
