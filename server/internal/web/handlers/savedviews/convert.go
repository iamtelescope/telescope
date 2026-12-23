package savedviews

import (
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
)

const timeLayout = "2006-01-02T15:04:05Z07:00"

func toSavedViewResponse(v svdomain.SavedView) savedViewResponse {
	return savedViewResponse{
		Slug:        v.Slug,
		Name:        v.Name,
		Description: v.Description,
		User:        toUserRef(v.Owner),
		Scope:       v.Scope,
		Shared:      v.Shared,
		Data:        toViewData(v.Data),
		CreatedAt:   v.CreatedAt.Format(timeLayout),
		UpdatedAt:   v.UpdatedAt.Format(timeLayout),
		UpdatedBy:   toUserRef(v.UpdatedBy),
		Version:     v.Version,
		Permissions: v.Permissions,
		Kind:        v.Kind,
		Manager:     v.ManagedBy,
	}
}

func toUserRef(u *svdomain.UserRef) *userRef {
	if u == nil {
		return nil
	}
	return &userRef{
		Username:  u.Username,
		FirstName: u.FirstName,
		LastName:  u.LastName,
	}
}

func toViewData(d svdomain.Data) viewData {
	return viewData{
		Columns:        d.Columns,
		Query:          d.Query,
		RawQuery:       d.RawQuery,
		From:           svdomain.EncodeTimePoint(d.From),
		To:             svdomain.EncodeTimePoint(d.To),
		TimeZone:       d.TimeZone,
		Limit:          d.Limit,
		GraphGroupBy:   d.GraphGroupBy,
		ShowGraph:      d.ShowGraph,
		ContextColumns: d.ContextColumns,
	}
}

func (in saveViewRequest) toDomain() (svdomain.CreateInput, svdomain.FieldErrors) {
	errs := svdomain.FieldErrors{}
	from, err := svdomain.DecodeTimePoint(in.Data.From)
	if err != nil {
		errs["data.from"] = err.Error()
	}
	to, err := svdomain.DecodeTimePoint(in.Data.To)
	if err != nil {
		errs["data.to"] = err.Error()
	}
	if len(errs) > 0 {
		return svdomain.CreateInput{}, errs
	}
	return svdomain.CreateInput{
		Scope:       in.Scope,
		Name:        in.Name,
		Description: in.Description,
		Shared:      in.Shared,
		Data: svdomain.Data{
			Columns:        in.Data.Columns,
			Query:          in.Data.Query,
			RawQuery:       in.Data.RawQuery,
			From:           from,
			To:             to,
			TimeZone:       in.Data.TimeZone,
			Limit:          in.Data.Limit,
			GraphGroupBy:   in.Data.GraphGroupBy,
			ShowGraph:      in.Data.ShowGraph,
			ContextColumns: in.Data.ContextColumns,
		},
	}, nil
}
