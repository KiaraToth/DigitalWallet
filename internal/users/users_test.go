package users_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"digitalwallet/internal/testdb"
	"digitalwallet/internal/users"
)

func signUp(t *testing.T, service *users.Service) (users.User, string) {
	t.Helper()
	tag := testdb.Unique("u")
	user, err := service.SignUp(context.Background(), users.SignUpForm{
		Email: strings.ToUpper(tag) + "@Example.com", Tag: "@" + tag, Name: "Test", Password: "correct horse",
	})
	if err != nil {
		t.Fatal(err)
	}
	return user, tag + "@example.com"
}

func TestSignUpAndSignIn(t *testing.T) {
	app, _ := testdb.Open(t)
	service := users.NewService(app)
	ctx := context.Background()
	user, email := signUp(t, service)

	if user.Email != email || user.IsAdmin || user.TimeZone != "UTC" {
		t.Errorf("new user = %+v; want a lowercase email, no admin rights and UTC", user)
	}
	if _, err := service.SignUp(ctx, users.SignUpForm{Email: email, Tag: testdb.Unique("u"), Name: "X", Password: "correct horse"}); !errors.Is(err, users.ErrEmailTaken) {
		t.Errorf("same email again: error = %v, want %v", err, users.ErrEmailTaken)
	}
	if _, err := service.SignUp(ctx, users.SignUpForm{Email: testdb.Unique("u") + "@example.com", Tag: strings.ToUpper(user.Tag), Name: "X", Password: "correct horse"}); !errors.Is(err, users.ErrTagTaken) {
		t.Errorf("same usertag in capitals: error = %v, want %v", err, users.ErrTagTaken)
	}

	if _, err := service.SignIn(ctx, email, "wrong horse", "test", false); !errors.Is(err, users.ErrWrongCredentials) {
		t.Errorf("wrong password: error = %v, want %v", err, users.ErrWrongCredentials)
	}
	if _, err := service.SignIn(ctx, "nobody@example.com", "correct horse", "test", false); !errors.Is(err, users.ErrWrongCredentials) {
		t.Errorf("unknown email: error = %v, want %v", err, users.ErrWrongCredentials)
	}

	token, err := service.SignIn(ctx, strings.ToUpper(email), "correct horse", "test", false)
	if err != nil {
		t.Fatal(err)
	}
	signedIn, _, err := service.Authenticate(ctx, token)
	if err != nil || signedIn.ID != user.ID {
		t.Fatalf("Authenticate = %+v, %v; want the new user", signedIn, err)
	}
	if _, _, err := service.Authenticate(ctx, "made-up-token"); !errors.Is(err, users.ErrNotSignedIn) {
		t.Errorf("made-up token: error = %v, want %v", err, users.ErrNotSignedIn)
	}
}

func TestChangePasswordSignsOutOtherSessions(t *testing.T) {
	app, _ := testdb.Open(t)
	service := users.NewService(app)
	ctx := context.Background()
	user, email := signUp(t, service)

	laptop, _ := service.SignIn(ctx, email, "correct horse", "laptop", false)
	phone, _ := service.SignIn(ctx, email, "correct horse", "phone", true)
	_, laptopSession, _ := service.Authenticate(ctx, laptop)

	if err := service.ChangePassword(ctx, user.ID, laptopSession, "wrong horse", "battery staple"); !errors.Is(err, users.ErrWrongPassword) {
		t.Fatalf("wrong current password: error = %v, want %v", err, users.ErrWrongPassword)
	}
	if err := service.ChangePassword(ctx, user.ID, laptopSession, "correct horse", "battery staple"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := service.Authenticate(ctx, phone); !errors.Is(err, users.ErrNotSignedIn) {
		t.Errorf("the phone is still signed in: %v", err)
	}
	if _, _, err := service.Authenticate(ctx, laptop); err != nil {
		t.Errorf("the laptop was signed out: %v", err)
	}
	if _, err := service.SignIn(ctx, email, "battery staple", "laptop", false); err != nil {
		t.Errorf("the new password doesn't work: %v", err)
	}
}

func TestOnlyOwnSessionsCanBeEnded(t *testing.T) {
	app, _ := testdb.Open(t)
	service := users.NewService(app)
	ctx := context.Background()
	owner, email := signUp(t, service)
	stranger, _ := signUp(t, service)

	token, _ := service.SignIn(ctx, email, "correct horse", "test", false)
	_, sessionID, _ := service.Authenticate(ctx, token)

	if err := service.RevokeSession(ctx, stranger.ID, sessionID); !errors.Is(err, users.ErrSessionNotFound) {
		t.Errorf("a stranger ending the session: error = %v, want %v", err, users.ErrSessionNotFound)
	}
	if err := service.RevokeSession(ctx, owner.ID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Authenticate(ctx, token); !errors.Is(err, users.ErrNotSignedIn) {
		t.Errorf("an ended session still works: %v", err)
	}
}

func TestOnlyTheOwnerRoleCanGrantAdmin(t *testing.T) {
	app, owner := testdb.Open(t)
	service := users.NewService(app)
	ctx := context.Background()
	user, _ := signUp(t, service)

	if err := users.SetAdmin(ctx, app, user.Tag, true); err == nil {
		t.Error("the app role granted admin rights")
	}
	if err := users.SetAdmin(ctx, owner, "@"+user.Tag, true); err != nil {
		t.Fatal(err)
	}
	if admin, _ := service.User(ctx, user.ID); !admin.IsAdmin {
		t.Error("the user is not an admin after grant-admin")
	}
}
