package launcher

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnnouncementFetchesPlainText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte("作者目前不知道要更新什么了，希望各位大佬能来提点意见QAQ\n"))
	}))
	defer server.Close()

	previous := announcementURL
	announcementURL = server.URL
	t.Cleanup(func() { announcementURL = previous })

	got, err := (&Launcher{}).Announcement()
	if err != nil {
		t.Fatalf("Announcement failed: %v", err)
	}
	want := "作者目前不知道要更新什么了，希望各位大佬能来提点意见QAQ"
	if got != want {
		t.Fatalf("Announcement = %q, want %q", got, want)
	}
}
