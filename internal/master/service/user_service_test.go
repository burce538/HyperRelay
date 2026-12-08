package service

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/cache"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupUserTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "user_service_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	model.DB = db
	return db
}

func TestAdminUserEditRejectsNegativeValuesWithoutWriting(t *testing.T) {
	db := setupUserTestDB(t)
	user := model.User{Username: "limits-check", MaxRules: 7, TrafficEnable: 1024}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	negative, negativeWide := -1, int64(-1)
	for name, edit := range map[string]AdminUserUpdateRequest{
		"rules": {MaxRules: &negative}, "quota": {TrafficEnable: &negativeWide},
		"quota alias": {Traffic: &negativeWide}, "usage": {TrafficUsed: &negativeWide}, "expiration": {Expire: &negativeWide},
	} {
		t.Run(name, func(t *testing.T) {
			note := "should not be committed"
			edit.Note = &note
			if _, err := DefaultUserService.AdminUpdateUser(t.Context(), int(user.ID), edit); !errors.Is(err, ErrLimitsOutOfRange) {
				t.Fatalf("rejected edit returned %v", err)
			}
			var stored model.User
			if err := db.First(&stored, user.ID).Error; err != nil || stored.MaxRules != 7 || stored.TrafficEnable != 1024 ||
				stored.TrafficUsed != 0 || stored.Expire != 0 || stored.Note != "" {
				t.Fatalf("rejected edit changed the account: %v", err)
			}
		})
	}
}

func TestInviteEditsShareDuplicateValidation(t *testing.T) {
	db := setupUserTestDB(t)
	first, second := model.User{Username: "first-inviter"}, model.User{Username: "second-inviter"}
	if err := db.Create(&first).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}

	code := "claim-code"
	var wg sync.WaitGroup
	results := make(chan error, 2)
	wg.Go(func() {
		_, err := DefaultUserService.AdminUpdateUser(t.Context(), int(first.ID), AdminUserUpdateRequest{InviteCode: &code})
		results <- err
	})
	wg.Go(func() { results <- DefaultUserService.UpdateUserColumn(t.Context(), second.ID, "invite_code", code) })
	wg.Wait()
	close(results)
	var succeeded, rejected int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, ErrInviteCodeTaken):
			rejected++
		default:
			t.Fatal(err)
		}
	}
	var assigned int64
	if err := db.Model(&model.User{}).Where("invite_code = ?", code).Count(&assigned).Error; err != nil ||
		assigned != 1 || succeeded != 1 || rejected != 1 {
		t.Fatalf("invite code split: success=%d rejection=%d assigned=%d err=%v", succeeded, rejected, assigned, err)
	}
}

func TestAdminBlankResetGeneratesPasswordAndRevokesSessions(t *testing.T) {
	db := setupUserTestDB(t)
	hashed, err := middleware.HashPassword("initial-test-password")
	if err != nil {
		t.Fatal(err)
	}
	user := model.User{Username: "blank-reset-target", Password: hashed}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := DefaultUserService.Login(t.Context(), user.Username, "initial-test-password"); err != nil {
		t.Fatal(err)
	}
	admin := &model.User{Admin: true}
	first, err := DefaultUserService.AdminResetPassword(t.Context(), admin, user.ID, "")
	if err != nil || len(first) < 12 {
		t.Fatalf("blank reset did not generate a strong password: %v", err)
	}
	var sessions int64
	if err := db.Model(&model.UserSession{}).Where("uid = ?", user.ID).Count(&sessions).Error; err != nil || sessions != 0 {
		t.Fatalf("blank reset left %d sessions: %v", sessions, err)
	}
	if _, _, err := DefaultUserService.Login(t.Context(), user.Username, first); err != nil {
		t.Fatal(err)
	}
	second, err := DefaultUserService.AdminResetPassword(t.Context(), admin, user.ID, "")
	if err != nil || first == second {
		t.Fatalf("consecutive blank resets reused a password: %v", err)
	}
	if _, _, err := DefaultUserService.Login(t.Context(), user.Username, first); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("previous password was not invalidated: %v", err)
	}
}

func TestRegisterRequiresPersistedPolicyAndConsumesOneVerification(t *testing.T) {
	db := setupUserTestDB(t)
	ctx := context.Background()
	svc := DefaultUserService
	req := RegisterRequest{Username: "one-time-first", Password: "fixture-password"}
	previousCache := cache.GlobalCache
	t.Cleanup(func() { cache.SetGlobalCacheForTest(previousCache) })

	expect := func(want error) {
		t.Helper()
		if _, _, err := svc.Register(ctx, &req); !errors.Is(err, want) {
			t.Fatalf("registration returned %v, expected %v", err, want)
		}
	}
	setPolicy := func(raw string) {
		t.Helper()
		if err := db.Save(&model.KV{Key: "site_info", Value: raw}).Error; err != nil {
			t.Fatal(err)
		}
	}
	expect(ErrAuthUnavailable)
	setPolicy("malformed")
	expect(ErrAuthUnavailable)
	setPolicy(`{"allow_register":false}`)
	expect(ErrRegistrationDisabled)
	setPolicy(`{"allow_register":true,"register_policy":2}`)
	expect(ErrInviteRegistrationRequired)
	setPolicy(`{"allow_register":true,"register_captcha_policy":1}`)
	expect(ErrCaptchaRequired)
	req.CaptchaKey = "one-use-token"
	cache.SetGlobalCacheForTest(nil)
	expect(ErrAuthUnavailable)

	verification := cache.NewCache(cache.Config{})
	cache.SetGlobalCacheForTest(verification)
	if err := verification.Set(ctx, "captcha_verified:"+req.CaptchaKey, "1", time.Minute); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for _, name := range []string{"one-time-first", "one-time-second"} {
		workers.Go(func() {
			attempt := req
			attempt.Username = name
			_, _, err := svc.Register(ctx, &attempt)
			results <- err
		})
	}
	workers.Wait()
	close(results)
	var accepted, rejected int
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrCaptchaInvalid):
			rejected++
		default:
			t.Fatal(err)
		}
	}
	var users, sessions int64
	db.Model(&model.User{}).Count(&users)
	db.Model(&model.UserSession{}).Count(&sessions)
	if accepted != 1 || rejected != 1 || users != 1 || sessions != 1 {
		t.Fatalf("accepted=%d rejected=%d users=%d sessions=%d", accepted, rejected, users, sessions)
	}
}

func TestUserService_LoginAndLogout(t *testing.T) {
	db := setupUserTestDB(t)
	ctx := context.Background()
	svc := DefaultUserService

	hashed, _ := middleware.HashPassword("secret123")
	user := &model.User{
		Username: "alice",
		Password: hashed,
		Banned:   false,
	}
	db.Create(user)

	// 1. 正常登录
	loggedUser, token, err := svc.Login(ctx, "alice", "secret123")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if loggedUser.ID != user.ID || token == "" {
		t.Fatalf("invalid login result: user=%+v, token=%s", loggedUser, token)
	}

	// 2. 错误密码
	if _, _, err := svc.Login(ctx, "alice", "wrongpwd"); err != ErrInvalidCredentials {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}

	// 3. 封禁用户
	db.Model(user).Update("banned", true)
	if _, _, err := svc.Login(ctx, "alice", "secret123"); err != ErrUserBanned {
		t.Fatalf("expected ErrUserBanned, got %v", err)
	}

	// 4. 登出
	if err := svc.Logout(ctx, token); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	var sessionCount int64
	db.Model(&model.UserSession{}).Where("token = ?", token).Count(&sessionCount)
	if sessionCount != 0 {
		t.Fatalf("expected session deleted after logout")
	}
}

func TestUserService_RegisterAndInviter(t *testing.T) {
	db := setupUserTestDB(t)
	ctx := context.Background()
	svc := DefaultUserService
	if err := db.Create(&model.KV{Key: "site_info", Value: `{"allow_register":true}`}).Error; err != nil {
		t.Fatal(err)
	}

	inviter := &model.User{
		Username:   "inviter_bob",
		Password:   "hash",
		InviteCode: "INVITE_BOB",
	}
	db.Create(inviter)

	// 1. 成功注册带邀请码
	req := &RegisterRequest{
		Username:   "new_member",
		Password:   "pass123",
		InviteCode: "INVITE_BOB",
	}
	created, token, err := svc.Register(ctx, req)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if created.Inviter != int64(inviter.ID) {
		t.Fatalf("expected inviter %d, got %d", inviter.ID, created.Inviter)
	}
	if created.TrafficEnable != 0 {
		t.Fatalf("expected default traffic_enable 0, got %d", created.TrafficEnable)
	}
	if created.Expire != 0 {
		t.Fatalf("expected default expire 0, got %d", created.Expire)
	}
	if token == "" {
		t.Fatalf("expected token generated")
	}

	// 2. 重复注册同名用户
	if _, _, err := svc.Register(ctx, req); err != ErrUsernameTaken {
		t.Fatalf("expected ErrUsernameTaken, got %v", err)
	}

	// 3. 错误邀请码
	req2 := &RegisterRequest{
		Username:   "another_member",
		Password:   "pass123",
		InviteCode: "NON_EXISTENT",
	}
	if _, _, err := svc.Register(ctx, req2); err != ErrInvalidInviteCode {
		t.Fatalf("expected ErrInvalidInviteCode, got %v", err)
	}
}

func TestUserService_GetUserInfo(t *testing.T) {
	db := setupUserTestDB(t)
	ctx := context.Background()
	svc := DefaultUserService

	group := &model.UserGroup{Name: "VIP 用户组"}
	db.Create(group)

	plan := &model.Plan{Name: "黄金季卡", Price: "30.00"}
	db.Create(plan)

	user := &model.User{
		Username: "carol",
		GroupID:  int64(group.ID),
		PlanID:   int64(plan.ID),
	}
	db.Create(user)

	// 规则数统计
	db.Create(&model.ForwardRule{UID: int64(user.ID), Name: "r1", ListenPort: 10001})
	db.Create(&model.ForwardRule{UID: int64(user.ID), Name: "r2", ListenPort: 10002})

	info, err := svc.GetUserInfo(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetUserInfo failed: %v", err)
	}
	if info.GroupName != "VIP 用户组" {
		t.Fatalf("expected group name 'VIP 用户组', got %s", info.GroupName)
	}
	if info.PlanName != "黄金季卡" || info.RenewPrice != "30.00" {
		t.Fatalf("expected plan name and price, got %s, %s", info.PlanName, info.RenewPrice)
	}
	if info.UsedRules != 2 {
		t.Fatalf("expected 2 used rules, got %d", info.UsedRules)
	}
	if info.InviteCode == "" {
		t.Fatalf("expected invite code generated if empty")
	}
}

func TestUserService_PasswordManagement(t *testing.T) {
	db := setupUserTestDB(t)
	ctx := context.Background()
	svc := DefaultUserService

	hashed, _ := middleware.HashPassword("oldpass123")
	user := &model.User{Username: "dave", Password: hashed}
	db.Create(user)

	admin := &model.User{Username: "admin_master", Admin: true}
	db.Create(admin)

	// 创建两个会话
	db.Create(&model.UserSession{UID: int64(user.ID), Token: "token_current"})
	db.Create(&model.UserSession{UID: int64(user.ID), Token: "token_other"})

	// 1. 用户自行改密: 原密码错误
	if _, err := svc.ChangePassword(ctx, user.ID, "wrong_old", "newpass123", "token_current"); err != ErrOldPasswordIncorrect {
		t.Fatalf("expected ErrOldPasswordIncorrect, got %v", err)
	}

	// 2. 用户自行改密成功: 其他会话被踢出，当前会话保留
	newPwd, err := svc.ChangePassword(ctx, user.ID, "oldpass123", "newpass123", "token_current")
	if err != nil || newPwd != "newpass123" {
		t.Fatalf("ChangePassword failed: %v, pwd=%s", err, newPwd)
	}
	var otherCount, currentCount int64
	db.Model(&model.UserSession{}).Where("token = ?", "token_other").Count(&otherCount)
	db.Model(&model.UserSession{}).Where("token = ?", "token_current").Count(&currentCount)
	if otherCount != 0 || currentCount != 1 {
		t.Fatalf("expected other sessions invalidated, other=%d, current=%d", otherCount, currentCount)
	}

	// 3. 管理员重置密码
	resetPwd, err := svc.AdminResetPassword(ctx, admin, user.ID, "admin_reset_888")
	if err != nil || resetPwd != "admin_reset_888" {
		t.Fatalf("AdminResetPassword failed: %v", err)
	}

	// 4. 非管理员重置 -> 拒绝
	if _, err := svc.AdminResetPassword(ctx, user, user.ID, "hack"); err != ErrUnauthorized {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}
}

func TestUserService_AdminManagementAndClean(t *testing.T) {
	db := setupUserTestDB(t)
	ctx := context.Background()
	svc := DefaultUserService

	// 创建初始管理员 (ID 1)
	rootAdmin := &model.User{Username: "root", Admin: true}
	db.Create(rootAdmin)

	// 1. 管理员创建用户
	created, err := svc.AdminCreateUser(ctx, "user_by_admin")
	if err != nil {
		t.Fatalf("AdminCreateUser failed: %v", err)
	}
	if created.Balance != "0.00" || created.GroupID != 1 {
		t.Fatalf("unexpected user fields: %+v", created)
	}

	// 2. 管理员更新用户属性
	maxR := 15
	note := "test admin update"
	updates := AdminUserUpdateRequest{
		Balance:    25.50,
		AffBalance: 10.00,
		MaxRules:   &maxR,
		Note:       &note,
	}
	updated, err := svc.AdminUpdateUser(ctx, int(created.ID), updates)
	if err != nil {
		t.Fatalf("AdminUpdateUser failed: %v", err)
	}
	if updated.Balance != "25.50" || updated.AffBalance != "10.00" {
		t.Fatalf("expected formatted balance, got %s, %s", updated.Balance, updated.AffBalance)
	}

	// 3. 越界限速拦截
	negSpeed := int64(-50)
	invalidUpdates := AdminUserUpdateRequest{
		SpeedLimit: &negSpeed,
	}
	if _, err := svc.AdminUpdateUser(ctx, int(created.ID), invalidUpdates); err != ErrLimitsOutOfRange {
		t.Fatalf("expected ErrLimitsOutOfRange, got %v", err)
	}

	// 4. 管理员删除用户 (ID > 1)
	if err := svc.AdminDeleteUsers(ctx, []uint{created.ID}); err != nil {
		t.Fatalf("AdminDeleteUsers failed: %v", err)
	}
	var count int64
	db.Model(&model.User{}).Where("id = ?", created.ID).Count(&count)
	if count != 0 {
		t.Fatalf("expected user deleted")
	}

}

func TestUserService_AdminListAndOrphanedRules(t *testing.T) {
	db := setupUserTestDB(t)
	ctx := context.Background()
	svc := DefaultUserService

	// 1. 创建测试用户
	u1 := &model.User{Username: "alice_admin_test", Balance: "10.00"}
	u2 := &model.User{Username: "bob_admin_test", Balance: "0.00"}
	db.Create(u1)
	db.Create(u2)
	db.Model(u2).Update("group_id", 0)

	// 2. 测试 AdminListUsers
	opt := UserListOption{
		Username: "admin_test",
		Page:     1,
		Size:     10,
	}
	users, total, err := svc.AdminListUsers(ctx, opt)
	if err != nil {
		t.Fatalf("AdminListUsers failed: %v", err)
	}
	if total != 2 || len(users) != 2 {
		t.Fatalf("expected 2 users, got total %d, len %d", total, len(users))
	}

	// 3. 测试 AdminGetUnusedUsers
	unused, err := svc.AdminGetUnusedUsers(ctx)
	if err != nil {
		t.Fatalf("AdminGetUnusedUsers failed: %v", err)
	}
	foundBob := false
	for _, u := range unused {
		if u.Username == "bob_admin_test" {
			foundBob = true
			break
		}
	}
	if !foundBob {
		t.Fatalf("expected bob in unused users")
	}

	// 4. 测试 AdminGetOrphanedRules
	// 创建孤立规则 (指向不存在的 uid 99999)
	r := model.ForwardRule{UID: 99999, Name: "Orphaned Rule", ListenPort: 29999}
	db.Create(&r)

	orphaned, err := svc.AdminGetOrphanedRules(ctx)
	if err != nil {
		t.Fatalf("AdminGetOrphanedRules failed: %v", err)
	}
	foundOrphan := false
	for _, o := range orphaned {
		if o.ID == r.ID {
			foundOrphan = true
			break
		}
	}
	if !foundOrphan {
		t.Fatalf("expected rule %d in orphaned rules", r.ID)
	}
}
