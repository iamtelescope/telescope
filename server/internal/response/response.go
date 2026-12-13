package response

type Validation struct {
	Result   bool              `json:"result"`
	Fields   map[string]string `json:"fields"`
	Columns  map[string]string `json:"columns"`
	NonField []string          `json:"non_field"`
}

type UIResponse struct {
	Result     bool       `json:"result"`
	Data       any        `json:"data"`
	Messages   []string   `json:"messages"`
	Errors     []string   `json:"errors"`
	Validation Validation `json:"validation"`
}

func New() *UIResponse {
	return &UIResponse{
		Result:   true,
		Data:     nil,
		Messages: []string{},
		Errors:   []string{},
		Validation: Validation{
			Result:   true,
			Fields:   map[string]string{},
			Columns:  map[string]string{},
			NonField: []string{},
		},
	}
}

func (r *UIResponse) WithData(data any) *UIResponse {
	r.Data = data
	return r
}

func (r *UIResponse) AddMessage(msg string) *UIResponse {
	if msg != "" {
		r.Messages = append(r.Messages, msg)
	}
	return r
}

func (r *UIResponse) AddError(msg string) *UIResponse {
	if msg != "" {
		r.Errors = append(r.Errors, msg)
	}
	return r
}

func (r *UIResponse) MarkFailed(err error) *UIResponse {
	if err == nil {
		return r
	}
	r.Errors = append(r.Errors, err.Error())
	r.Result = false
	return r
}

func (r *UIResponse) MarkFailedMessage(msg string) *UIResponse {
	if msg == "" {
		return r
	}
	r.Errors = append(r.Errors, msg)
	r.Result = false
	return r
}

func (r *UIResponse) MarkOK(msg string) *UIResponse {
	r.AddMessage(msg)
	r.Result = true
	return r
}

func (r *UIResponse) MarkInvalid(fields map[string]string, nonField []string) *UIResponse {
	r.Validation.Result = false
	if len(fields) > 0 {
		fieldsCopy := make(map[string]string, len(fields))
		columnsCopy := make(map[string]string, len(fields))
		for k, v := range fields {
			fieldsCopy[k] = v
			columnsCopy[k] = v
		}
		r.Validation.Fields = fieldsCopy
		r.Validation.Columns = columnsCopy
	}
	if len(nonField) > 0 {
		r.Validation.NonField = nonField
	}
	return r
}
