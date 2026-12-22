package main

import (
	"context"
	"strconv"
	"sync"

	"github.com/yekern/gin-simple-framework/auth"
)

// User 是前台用户；Admin 是后台管理员。两个不同的用户类型对应两个独立的 JWT Guard。
type User struct {
	ID           uint64
	Email        string
	PasswordHash string
}

func (u User) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u User) AuthPassword() string   { return u.PasswordHash }

type Admin struct {
	ID           uint64
	Username     string
	PasswordHash string
}

func (a Admin) AuthIdentifier() string { return strconv.FormatUint(a.ID, 10) }
func (a Admin) AuthPassword() string   { return a.PasswordHash }

// userStore / adminStore 是示例用的内存 Provider；真实项目用 auth.GORMProvider[U]{DB: db}。
type userStore struct {
	mu      sync.RWMutex
	byID    map[string]*User
	byLogin map[string]*User
}

func newUserStore() (*userStore, error) {
	hash, err := auth.HashPassword("secret")
	if err != nil {
		return nil, err
	}
	u := &User{ID: 1001, Email: "tom@example.com", PasswordHash: hash}
	return &userStore{
		byID:    map[string]*User{u.AuthIdentifier(): u},
		byLogin: map[string]*User{u.Email: u},
	}, nil
}

func (s *userStore) Find(_ context.Context, id string) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if u, ok := s.byID[id]; ok {
		return u, nil
	}
	return nil, auth.ErrUserNotFound
}

func (s *userStore) FindByLogin(_ context.Context, login string) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if u, ok := s.byLogin[login]; ok {
		return u, nil
	}
	return nil, auth.ErrUserNotFound
}

type adminStore struct {
	mu      sync.RWMutex
	byID    map[string]*Admin
	byLogin map[string]*Admin
}

func newAdminStore() (*adminStore, error) {
	hash, err := auth.HashPassword("secret")
	if err != nil {
		return nil, err
	}
	a := &Admin{ID: 2001, Username: "admin", PasswordHash: hash}
	return &adminStore{
		byID:    map[string]*Admin{a.AuthIdentifier(): a},
		byLogin: map[string]*Admin{a.Username: a},
	}, nil
}

func (s *adminStore) Find(_ context.Context, id string) (*Admin, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if a, ok := s.byID[id]; ok {
		return a, nil
	}
	return nil, auth.ErrUserNotFound
}

func (s *adminStore) FindByLogin(_ context.Context, login string) (*Admin, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if a, ok := s.byLogin[login]; ok {
		return a, nil
	}
	return nil, auth.ErrUserNotFound
}
