// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import "context"

// Login is SignIn with a username and password from source, for the tests: the server signs in
// through SignIn, which also handles two-factor and device cookies (#670).
func (s *Service) Login(ctx context.Context, username, password, source string) (string, Principal, error) {
	in, err := s.SignIn(ctx, Attempt{Username: username, Password: password, Source: source})
	return in.Session, in.Principal, err
}

// ChangePassword is ChangePasswordFrom with a new session from source alone, for the tests.
func (s *Service) ChangePassword(ctx context.Context, userID int64, current, next, source string, revokeTokens bool) (PasswordChanged, error) {
	return s.ChangePasswordFrom(ctx, userID, current, next, NewSession{Source: source}, revokeTokens)
}
