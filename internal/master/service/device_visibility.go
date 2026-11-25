package service

import (
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"
)

func canViewDevice(user *model.User, group model.DeviceGroup) bool {
	if user == nil {
		return false
	}
	if user.Admin {
		return true
	}
	if group.HideStatus == 2 || (group.IsSingleTunnel() && group.UID != int64(user.ID)) {
		return false
	}
	if group.EnableForGID == "" {
		return true
	}
	for _, id := range strings.Split(group.EnableForGID, ",") {
		if strings.TrimSpace(id) == strconv.FormatInt(user.GroupID, 10) {
			return true
		}
	}
	return false
}
