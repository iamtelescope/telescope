package users

import (
	"github.com/iamtelescope/telescope/internal/domain/model"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
)

func toWhoamiResponse(u model.User, perms []string, groups []whoamiGroup) whoamiResponse {
	return whoamiResponse{
		Username:    u.Username,
		FirstName:   u.FirstName,
		LastName:    u.LastName,
		Type:        u.Provider,
		AvatarURL:   u.AvatarURL,
		Permissions: perms,
		Groups:      groups,
	}
}

func toCreatedUserResponse(r usersdomain.CreateInvitedResult) createdUserResponse {
	return createdUserResponse{
		Username:   r.User.Username,
		FirstName:  r.User.FirstName,
		LastName:   r.User.LastName,
		InviteCode: r.Code,
	}
}

func (in createUserRequest) toDomain() usersdomain.CreateInvitedInput {
	return usersdomain.CreateInvitedInput{
		Username:  in.Username,
		FirstName: in.FirstName,
		LastName:  in.LastName,
	}
}
