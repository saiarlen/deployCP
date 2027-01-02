package bootstrap

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestSeparatedOperationGuard(t *testing.T) {
	app := fiber.New()
	app.Use(separatedOperations)
	app.Use(func(c *fiber.Ctx) error { return c.SendStatus(204) })
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/settings", 204},
		{"POST", "/settings/general", 204},
		{"POST", "/settings/branding", 204},
		{"POST", "/settings/accent", 204},
		{"POST", "/settings", 501},
		{"POST", "/settings/services/expand", 204},
		{"POST", "/profile/password", 204},
		{"POST", "/settings/security/database-access", 204},
		{"POST", "/services/nginx/actions/restart", 204},
		{"POST", "/apps/1/manage/database/3/adminer", 204},
		{"POST", "/platforms", 204},
		{"POST", "/websites/1/manage/create-app", 204},
		{"POST", "/websites/1/manage/ftp-users", 204},
		{"POST", "/websites/1/manage/ftp-users/2/delete", 204},
		{"POST", "/apps/1/manage/ftp-users/2/password", 204},
		{"POST", "/apps/1/manage/ftp-users/2/exec", 501},
		{"POST", "/websites/1/manage/ftp-users/2", 501},
		{"POST", "/websites/1/manage/create-app/extra", 501},
		{"POST", "/websites", 501},
		{"POST", "/apps", 501},
		{"POST", "/platforms/ref/manage/ops/backup", 204},
		{"POST", "/platforms/ref/manage/ops/runtime-restart", 204},
		{"POST", "/platforms/ref/manage/ops/restore", 204},
		{"POST", "/platforms/ref/manage/ops/repair", 204},
		{"POST", "/platforms/ref/manage/ops/deploy", 204},
		{"POST", "/platforms/ref/manage/ops/deploy-config", 204},
		{"POST", "/websites/1/manage/ssl/import", 204},
		{"POST", "/apps/3/manage/ssl/self-signed", 204},
		{"POST", "/websites/2/manage/ssl/3/delete", 204},
		{"POST", "/websites/2/manage/ssl/3/run", 501},
		{"POST", "/apps/1/manage/ssl/3/delete", 501},
		{"POST", "/websites/1/manage/site-user/2/password", 204},
		{"POST", "/websites/1/manage/site-user/2/delete", 204},
		{"POST", "/apps/1/manage/site-user", 204},
		{"POST", "/websites/1/manage/site-user", 204},
		{"POST", "/apps/1/manage/site-user/3/password", 204},
		{"POST", "/apps/1/manage/site-user/3/delete", 204},
		{"POST", "/apps/1/manage/site-user/3/exec", 501},
		{"POST", "/websites/1/manage/site-user/3/delete/extra", 501},
		{"POST", "/websites/1/manage/domain", 204},
		{"POST", "/apps/1/manage/domain/2/delete", 204},
		{"POST", "/apps/1/manage/domain/2/change", 501},
		{"POST", "/websites/1/manage/security/ip-access", 204},
		{"POST", "/websites/1/manage/security/bot-block", 204},
		{"POST", "/websites/1/manage/security/ip-block/3/delete", 204},
		{"POST", "/websites/1/manage/security/basic-auth", 204},
		{"POST", "/websites/1/manage/security/cloudflare", 204},
		{"POST", "/websites/1/manage/security/basic-auth/3/delete", 501},
		{"POST", "/settings/runtime-versions/go/default", 204},
		{"POST", "/settings/runtime-versions/node/default", 204},
		{"POST", "/settings/runtime-versions/php/default", 204},
		{"POST", "/settings/runtime-versions/node/repository", 501},
		{"POST", "/apps/1/manage/redis", 204},
		{"POST", "/apps/1/manage/redis/2/password", 204},
		{"POST", "/websites/1/elfinder", 204},
		{"POST", "/websites/1/delete", 204},
		{"POST", "/websites/1", 204},
		{"POST", "/websites/1/toggle", 204},
		{"POST", "/websites/1/manage/varnish", 204},
		{"POST", "/websites/1/manage/php-settings", 204},
		{"POST", "/websites/1/manage/upload-limit", 204},
		{"POST", "/websites/1/manage/platform-runtime", 204},
		{"POST", "/websites/1/manage/delete-app", 204},
		{"POST", "/websites/1/delete/all", 501},
		{"POST", "/apps/1", 204},
		{"POST", "/apps/1/delete", 204},
		{"POST", "/apps/1/manage/runtime-settings", 204},
		{"POST", "/apps/1/manage/runtime-settings/extra", 501},
		{"POST", "/settings/runtime-versions/go/add", 204},
		{"POST", "/settings/runtime-versions/node/remove", 204},
		{"POST", "/settings/runtime-versions/php/add", 204},
		{"POST", "/settings/runtime-versions/python/remove", 204},
		{"POST", "/settings/runtime-versions/python/default", 501},
		{"POST", "/settings/runtime-versions/php/repository", 204},
		{"POST", "/settings/runtime-versions/custom/add", 501},
		{"POST", "/settings/firewall", 204},
		{"POST", "/settings/firewall/ssh-protection", 204},
		{"POST", "/settings/firewall/3/delete", 204},
		{"POST", "/settings/firewall/3/exec", 501},
		{"POST", "/apps/1/manage/database", 204},
		{"POST", "/websites/1/manage/database/2/password", 204},
		{"POST", "/websites/1/manage/cron-jobs", 204},
		{"POST", "/websites/1/manage/cron-jobs/3/delete", 204},
		{"POST", "/websites/1/manage/cron-jobs/3/run", 501},
		{"GET", "/websites/1/elfinder/", 204},
		{"POST", "/updates/install", 204},
	} {
		resp, err := app.Test(httptest.NewRequest(tc.method, tc.path, nil))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, resp.StatusCode, tc.want)
		}
	}
}
