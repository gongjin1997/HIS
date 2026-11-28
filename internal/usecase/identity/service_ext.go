package identity

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/crypto"
)

func (s *Service) ListPermissions(ctx context.Context) ([]domain.Permission, error) {
	return s.repo.ListPermissions(ctx)
}

func (s *Service) ListDictionaries(ctx context.Context, tenantID, group string) ([]domain.Dictionary, error) {
	return s.repo.ListDictionaries(ctx, tenantID, group)
}

func (s *Service) UpsertDictionary(ctx context.Context, tc auth.TrustedContext, tenantID, group, key, value, desc string, extra map[string]any) (domain.Dictionary, error) {
	group, key = strings.TrimSpace(group), strings.TrimSpace(key)
	if group == "" || key == "" {
		return domain.Dictionary{}, domain.ValidationError("字典分组与键名不能为空")
	}
	d, err := s.repo.UpsertDictionary(ctx, tenantID, group, key, value, desc, extra, tc.SubjectID)
	if err == nil {
		s.RecordAudit(ctx, tc, "iam", "DICT_UPSERT", "dictionary", d.DictGroup+":"+d.DictKey, 200, "维护系统字典 "+d.DictGroup+"/"+d.DictKey)
	}
	return d, err
}

func (s *Service) DeleteDictionary(ctx context.Context, tc auth.TrustedContext, tenantID, dictID string) error {
	err := s.repo.DeleteDictionary(ctx, tenantID, dictID)
	if err == nil {
		s.RecordAudit(ctx, tc, "iam", "DICT_DELETE", "dictionary", dictID, 200, "删除系统字典 "+dictID)
	}
	return err
}

func (s *Service) Now() time.Time {
	return s.repo.Now()
}

func (s *Service) ListORCTickets(ctx context.Context, tenantID, status string) ([]domain.ORCTicket, error) {
	return s.repo.ListORCTickets(ctx, tenantID, status)
}

func (s *Service) CreateORCTicket(ctx context.Context, tc auth.TrustedContext, tenantID, ticketNo, title, targetEnv, riskLevel string, validFrom, validUntil time.Time) (domain.ORCTicket, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return domain.ORCTicket{}, domain.ValidationError("变更工单标题不能为空")
	}
	if validFrom.IsZero() {
		validFrom = s.repo.Now()
	}
	if validUntil.IsZero() || !validUntil.After(validFrom) {
		validUntil = validFrom.Add(24 * time.Hour)
	}
	t, err := s.repo.CreateORCTicket(ctx, tenantID, strings.TrimSpace(ticketNo), title, targetEnv, riskLevel, tc.Username, validFrom, validUntil)
	if err == nil {
		s.RecordAudit(ctx, tc, "iam", "ORC_TICKET_CREATE", "orc_ticket", t.TicketNo, 201, fmt.Sprintf("提交 ORC 变更工单 %s (%s)", t.TicketNo, t.Title))
	}
	return t, err
}

func (s *Service) DecideORCTicket(ctx context.Context, tc auth.TrustedContext, tenantID, ticketID string, approve bool, rejectReason string) (domain.ORCTicket, error) {
	status := "APPROVED"
	action := "ORC_TICKET_APPROVE"
	if !approve {
		status = "REJECTED"
		action = "ORC_TICKET_REJECT"
	}
	t, err := s.repo.DecideORCTicket(ctx, tenantID, ticketID, status, tc.Username, strings.TrimSpace(rejectReason))
	if err == nil {
		s.RecordAudit(ctx, tc, "iam", action, "orc_ticket", t.TicketNo, 200, fmt.Sprintf("审批 ORC 变更工单 %s -> %s", t.TicketNo, status))
	}
	return t, err
}

func (s *Service) VerifyORCTicket(ctx context.Context, tenantID, ticketNo, targetEnv string) domain.ORCCheckResult {
	t, err := s.repo.GetORCTicketByNo(ctx, tenantID, strings.TrimSpace(ticketNo))
	if err != nil {
		return domain.ValidateORCTicket(nil, targetEnv, s.repo.Now())
	}
	return domain.ValidateORCTicket(t, targetEnv, s.repo.Now())
}

func (s *Service) UnlockUser(ctx context.Context, tc auth.TrustedContext, tenantID, userID string) error {
	err := s.repo.UnlockUser(ctx, tenantID, userID)
	if err == nil {
		s.RecordAudit(ctx, tc, "iam", "USER_UNLOCK", "user", userID, 200, "管理员解锁并恢复账号 "+userID)
	}
	return err
}

func (s *Service) ChangePassword(ctx context.Context, tc auth.TrustedContext, oldPassword, newPassword string) error {
	u, err := s.repo.GetUserByUsername(ctx, tc.Username)
	if err != nil {
		return err
	}
	if !crypto.VerifyPassword(oldPassword, u.PasswordHash) {
		return domain.NewError(domain.ErrUnauthorized, "INVALID_OLD_PASSWORD", "原密码校验失败", nil)
	}
	if err := crypto.ValidatePasswordPolicy(u.Username, newPassword); err != nil {
		return domain.ValidationError(err.Error())
	}
	newHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.repo.UpdateUserPasswordHash(ctx, u.TenantID, u.UserID, newHash); err != nil {
		return err
	}
	s.RecordAudit(ctx, tc, "iam", "AUTH_PASSWORD_CHANGE", "user", u.UserID, 200, "用户修改登录密码")
	return nil
}

func (s *Service) AssignUserRoles(ctx context.Context, tc auth.TrustedContext, tenantID, userID string, roleIDs []string) error {
	err := s.repo.AssignUserRoles(ctx, tenantID, userID, roleIDs)
	if err == nil {
		s.RecordAudit(ctx, tc, "iam", "USER_ROLES_ASSIGN", "user", userID, 200, fmt.Sprintf("更新用户 %s 角色分配 (%d 角色)", userID, len(roleIDs)))
	}
	return err
}
