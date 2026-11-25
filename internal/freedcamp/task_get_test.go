package freedcamp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskGetHTMLOnlyWhenAsked(t *testing.T) {
	f := newFake(t)
	f.json("GET tasks/1528", fixture(t, "task_1528"))
	c := f.client(t)

	task, err := c.TaskGet(ctx, "1528", false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(task)
	if task.DescriptionHTML != "" || strings.Contains(string(b), "description_html") {
		t.Fatalf("description_html without html: %s", b)
	}

	task, err = c.TaskGet(ctx, "1528", true)
	if err != nil {
		t.Fatal(err)
	}
	if want := "<p>пат<br />\n </p>\n"; task.DescriptionHTML != want {
		t.Fatalf("description_html = %q, want %q", task.DescriptionHTML, want)
	}
	if task.Description != "пат" || task.Comments[0].Text != "ghngfhnf & more" {
		t.Fatalf("description and comments should stay plain text: %+v", task)
	}
}
