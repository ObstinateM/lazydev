package daemon_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ObstinateM/lazydev/internal/api"
)

// expectPreview compares what a preset of a workspace would change.
func (m *team) expectPreview(name, preset, want string) {
	m.t.Helper()
	if got := preview(m.t, m.open(name), preset); got != want {
		m.t.Errorf("%s would change %q, want %q", preset, got, want)
	}
}

// preset chooses one, and returns what stays for other workspaces.
func (m *team) preset(name, preset string) []api.Kept {
	m.t.Helper()
	result, err := m.client.SetPreset(m.t.Context(), m.open(name).ID, api.PresetRequest{Preset: preset, SwitchOptions: noRestart})
	if err != nil || len(result.Failures) != 0 {
		m.t.Fatalf("preset: %+v, %v", result.Failures, err)
	}
	return result.Kept
}

const presetsOfBlog = "presets: { away: { db: int }, quiet: { db: \"off\" }, here: {} }\n"

// A preset of one workspace gives another mode to a service that a second one
// uses. It stays, and the preview says so instead of announcing a stop.
func TestAPresetDoesNotMoveWhatAnotherWorkspaceUses(t *testing.T) {
	files, _ := remotes(t)
	files["blog"] += presetsOfBlog
	m := newTeam(t, "", files)
	m.up("shop")
	m.up("blog")
	pid := m.pid("shop", "db")

	for _, step := range []struct{ preset, want, mode string }{
		{"away", "db local>int stays for shop", "int"}, {"quiet", "db int>off stays for shop", "off"},
	} {
		m.expectPreview("blog", step.preset, step.want)
		kept := m.preset("blog", step.preset)
		if len(kept) != 1 || kept[0].Service != "db" || workspaceNames(kept[0].UsedBy) != "shop" ||
			!strings.Contains(kept[0].Message, "The mode "+step.mode+" applies once it has stopped") {
			t.Errorf("kept = %+v", kept)
		}
		blog := m.expect("blog", "site=running(blog) db=running(blog shop)")
		if db := service(t, blog, "db"); db.Mode != "local" || db.WantedMode != step.mode || len(service(t, blog, "site").Outdated) != 0 {
			t.Errorf("unexpected services: %+v", blog.Services)
		}
		// The choice is the one of the preset, although it does not apply yet.
		if blog.Preset != step.preset || blog.PresetModified {
			t.Errorf("the preset is %s, modified: %v", blog.Preset, blog.PresetModified)
		}
		m.expectPreview("blog", step.preset, "")
	}
	m.expectPreview("blog", "here", "db off>local")
	if shop := m.open("shop"); m.pid("shop", "db") != pid || len(shop.Warnings) != 0 || len(service(t, shop, "web").Outdated) != 0 || shop.Preset != "" {
		t.Errorf("the preset of blog changed shop: %+v", shop)
	}

	// Nobody else needs it now, so the same preset moves it.
	m.preset("blog", "away")
	m.down("shop")
	m.expect("blog", "site=running(blog) db=running(blog)")
	m.expectPreview("blog", "away", "site restarts:DB; db stops")
	if kept := m.preset("blog", "away"); len(kept) != 0 {
		t.Errorf("kept = %+v", kept)
	}
	m.expect("blog", "site=running(blog) db=remote")
}

func TestUpWithAPresetTakesWhatRunsForAnotherWorkspace(t *testing.T) {
	files, port := remotes(t)
	files["blog"] += presetsOfBlog
	m := newTeam(t, "", files)
	m.up("shop")
	pid := m.pid("shop", "db")
	m.expectPreview("blog", "away", "db local>int stays for shop")
	result, err := m.client.UpPreset(t.Context(), m.open("blog").ID, "away")
	if err != nil || len(result.Failures) != 0 || len(result.Kept) != 1 || result.Kept[0].Service != "db" {
		t.Fatalf("%+v, %v", result, err)
	}
	waitFile(t, result.Workspace, "site", fmt.Sprintf("http://localhost:%d", port))
	m.expect("blog", "site=running(blog) db=running(blog shop)")
	if m.pid("shop", "db") != pid {
		t.Error("db started again")
	}
}

// A workspace that runs with a remote leaves the service of another one alone.
func TestAPresetOfAWorkspaceThatRunsWithoutTheSharedService(t *testing.T) {
	files, _ := remotes(t)
	files["blog"] += presetsOfBlog
	m := newTeam(t, "", files)
	m.preset("blog", "away")
	m.up("blog")
	m.up("shop")
	pid := m.pid("shop", "db")
	m.expectPreview("blog", "quiet", "site restarts:DB; db int>off")
	if kept := m.preset("blog", "quiet"); len(kept) != 0 {
		t.Errorf("kept = %+v", kept)
	}
	m.expect("shop", "web=running(shop) db=running(shop)")
	if db := service(t, m.open("blog"), "db"); db.State != api.StateOff || m.pid("shop", "db") != pid {
		t.Errorf("unexpected service: %+v", db)
	}
}

// The run of a shared service has the choices of who started it.
func TestAPresetWithAConfigForASharedService(t *testing.T) {
	files := configured()
	for _, name := range []string{"shop", "blog"} {
		files[name] += "presets: { alone: { api: { config: alone } } }\n"
	}
	m := newTeam(t, "", files)
	m.up("shop")
	m.up("blog")
	pid := m.pid("shop", "api")
	m.expectPreview("blog", "alone", "api +default>alone as in shop")
	m.expectPreview("shop", "alone", "api +default>alone restarts:command,depends_on also for blog")
	m.preset("blog", "alone")
	if api := service(t, m.open("shop"), "api"); len(api.Outdated) != 0 || m.pid("shop", "api") != pid {
		t.Errorf("the preset of blog changed the service of shop: %+v", api)
	}
	m.expectPreview("blog", "", "api +alone>default")
}

// A preset speaks for a whole workspace, so those of an included file, and its
// default one, only count there.
func TestPresetsOfAnIncludedFileDoNotCount(t *testing.T) {
	files, _ := remotes(t)
	files["data"] = "preset: elsewhere\npresets: { elsewhere: { db: int } }\n" + files["data"]
	m := newTeam(t, "", files)
	expectChosen(t, m.open("data"), "[elsewhere] db=int+default")
	if blog := m.open("blog"); blog.Preset != "" || len(blog.Presets) != 0 || service(t, blog, "db").Mode != "local" {
		t.Errorf("blog has the preset of an included file: %+v", blog)
	}
}
