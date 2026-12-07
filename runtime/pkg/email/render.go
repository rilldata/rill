package email

// RenderScheduledReport returns the email that SendScheduledReport sends, without sending it.
func (c *Client) RenderScheduledReport(opts *ScheduledReport) (*Message, error) {
	r := &renderSender{}
	err := (&Client{Sender: r, templates: c.templates}).SendScheduledReport(opts)
	if err != nil {
		return nil, err
	}
	return r.msg, nil
}

// RenderAlertStatus returns the email that SendAlertStatus sends, without sending it.
func (c *Client) RenderAlertStatus(opts *AlertStatus) (*Message, error) {
	r := &renderSender{}
	err := (&Client{Sender: r, templates: c.templates}).SendAlertStatus(opts)
	if err != nil {
		return nil, err
	}
	return r.msg, nil
}

// renderSender keeps the message it's asked to send instead of sending it.
type renderSender struct {
	msg *Message
}

func (s *renderSender) Send(msg *Message) error {
	s.msg = msg
	return nil
}
