package httpapi_test

import (
	"net/http"
	"testing"

	"ffos/internal/httpapi"
)

// appProbe 是每个内部应用的一条「服务已构造」探针：以管理员会话请求该应用的一个只读接口。
var appProbe = map[string]string{
	"settings":         "/api/v1/users",
	"devices":          "/api/v1/device/info",
	"files":            "/api/v1/file-roots",
	"apps":             "/api/v1/apps",
	"metrics":          "/api/v1/metrics/current",
	"resource-manager": "/api/v1/resmon/summary",
}

// TestInternalAppTrimmedServerServesEnabledApp 验证仅启用单个应用时，该应用的路由背后确实构造了服务。
// 路由注册（routes）与服务构造（initAppServices）是两处独立的启用判断：只有一处生效时，
// 路由存在但服务为 nil，用户一访问就是空指针。未登录的探针只能看到 401，发现不了这种错误。
func TestInternalAppTrimmedServerServesEnabledApp(t *testing.T) {
	for appID, path := range appProbe {
		t.Run(appID, func(t *testing.T) {
			env := newEnvWithOpts(t, nil,
				httpapi.WithInternalApps(selectionFor(t, appID)),
				httpapi.WithPlatform(&fakeProvider{}),
			)
			cookie, csrf := env.setupAdmin()
			rec := env.request(http.MethodGet, path, nil, cookie, csrf)
			if rec.Code >= http.StatusInternalServerError {
				t.Fatalf("仅启用 %s 时 GET %s 状态码 = %d，响应 = %s", appID, path, rec.Code, rec.Body.String())
			}
		})
	}
}
