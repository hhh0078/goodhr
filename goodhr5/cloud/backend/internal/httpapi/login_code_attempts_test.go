// 本文件验证登录验证码累计三次错误即失效、并发校验安全及网页和插件共用错误次数。
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// TestLoginCodeAttempts 验证内存和两个独立Redis客户端遵守同样的验证码次数与消费约定。
func TestLoginCodeAttempts(t *testing.T) {
	for _, mode := range []string{"memory", "redis"} {
		t.Run(mode, func(t *testing.T) {
			stores := []AuthStore{NewMemoryAuthStore()}
			if mode == "redis" {
				first := wechatLoginTestRedis(t)
				second := redis.NewClient(first.Options())
				t.Cleanup(func() { _ = second.Close() })
				stores = []AuthStore{&RedisAuthStore{client: first}, &RedisAuthStore{client: second}}
			}
			verifyLoginCodeAttempts(t, stores)
		})
	}
}

// verifyLoginCodeAttempts 通过黑盒行为检查三次错误、换码重置、账号隔离和并发只能成功一次。
func verifyLoginCodeAttempts(t *testing.T, stores []AuthStore) {
	t.Helper()
	for _, wrongCount := range []int{0, 1, 2, 3} {
		t.Run(fmt.Sprintf("wrong-%d", wrongCount), func(t *testing.T) {
			email := t.Name() + "@example.com"
			if err := stores[0].SaveLoginCode(email, "1234", time.Minute); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < wrongCount; i++ {
				if ok, err := stores[i%len(stores)].ConsumeLoginCode(email, "9999"); err != nil || ok {
					t.Fatalf("错误验证码被接受或校验出错：%v %v", ok, err)
				}
			}
			ok, err := stores[len(stores)-1].ConsumeLoginCode(email, "1234")
			if err != nil || ok != (wrongCount < 3) {
				t.Fatalf("输错%d次后正确码结果=%v err=%v", wrongCount, ok, err)
			}
			if ok, err := stores[0].ConsumeLoginCode(email, "1234"); err != nil || ok {
				t.Fatalf("已消费或已失效验证码被重复接受：%v %v", ok, err)
			}
			if err := stores[0].SaveLoginCode(email, "5678", time.Minute); err != nil {
				t.Fatal(err)
			}
			if ok, err := stores[0].ConsumeLoginCode(email, "1234"); err != nil || ok {
				t.Fatalf("换码后旧验证码仍有效：%v %v", ok, err)
			}
			if ok, err := stores[len(stores)-1].ConsumeLoginCode(email, "5678"); err != nil || !ok {
				t.Fatalf("新验证码未重置错误次数：%v %v", ok, err)
			}
		})
	}
	t.Run("account-isolation", func(t *testing.T) {
		for _, email := range []string{"attempt-a@example.com", "attempt-b@example.com"} {
			if err := stores[0].SaveLoginCode(email, "1234", time.Minute); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < 3; i++ {
			if _, err := stores[0].ConsumeLoginCode("attempt-a@example.com", "wrong"); err != nil {
				t.Fatal(err)
			}
		}
		if ok, err := stores[0].ConsumeLoginCode("attempt-b@example.com", "1234"); err != nil || !ok {
			t.Fatalf("其他账号的验证码受到影响：%v %v", ok, err)
		}
	})
	for _, wrong := range []bool{true, false} {
		t.Run(fmt.Sprintf("concurrent-wrong-%v", wrong), func(t *testing.T) {
			email := t.Name() + "@example.com"
			if err := stores[0].SaveLoginCode(email, "1234", time.Minute); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			results := make(chan bool, 12)
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func(store AuthStore) {
					defer wg.Done()
					code := "1234"
					if wrong {
						code = "wrong"
					}
					ok, err := store.ConsumeLoginCode(email, code)
					if err != nil {
						t.Error(err)
					}
					results <- ok
				}(stores[i%len(stores)])
			}
			wg.Wait()
			close(results)
			successes := 0
			for ok := range results {
				if ok {
					successes++
				}
			}
			if (wrong && successes != 0) || (!wrong && successes != 1) {
				t.Fatalf("并发验证码消费成功次数不正确：%d", successes)
			}
			if ok, err := stores[0].ConsumeLoginCode(email, "1234"); err != nil || ok {
				t.Fatalf("并发请求后验证码仍有效：%v %v", ok, err)
			}
		})
	}
}

// TestLoginCodeRedisLifetime 验证旧字符串验证码可用，失败次数不会延长验证码有效期。
func TestLoginCodeRedisLifetime(t *testing.T) {
	client := wechatLoginTestRedis(t)
	store := &RedisAuthStore{client: client}
	ctx := context.Background()
	email := "legacy-code@example.com"
	if err := client.Set(ctx, loginCodeKey(email), "1234", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	before := client.PTTL(ctx, loginCodeKey(email)).Val()
	if ok, err := store.ConsumeLoginCode(email, "wrong"); err != nil || ok {
		t.Fatalf("错误验证码校验失败：%v %v", ok, err)
	}
	if ttl := client.PTTL(ctx, loginCodeFailuresKey(email)).Val(); ttl <= 0 || ttl > before {
		t.Fatalf("错误次数有效期异常：%v，原验证码有效期：%v", ttl, before)
	}
	if err := client.Del(ctx, loginCodeKey(email)).Err(); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.ConsumeLoginCode(email, "1234"); err != nil || ok {
		t.Fatalf("已删除验证码仍有效：%v %v", ok, err)
	}
	if err := store.SaveLoginCode(email, "5678", 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.ConsumeLoginCode(email, "5678"); err != nil || ok {
		t.Fatalf("零有效期验证码仍有效：%v %v", ok, err)
	}
}

// TestLoginCodeSharedRoutes 验证网页和插件累计共享三次错误，失效、空码和正确旧码均只提示验证码错误。
func TestLoginCodeSharedRoutes(t *testing.T) {
	server := mustNewServer(t)
	routes := server.Routes()
	email := "shared-code@example.com"
	loginForTest(t, routes, email)
	if err := server.auth.store.SaveLoginCode(email, "1234", time.Minute); err != nil {
		t.Fatal(err)
	}
	for i, code := range []string{"9999", "wrong-length", "", "1234", "0000", "1234"} {
		path := "/api/auth/login"
		if i%2 == 1 {
			path = "/api/auth/extension-login"
		}
		body, _ := json.Marshal(map[string]any{"email": email, "code": code, "agreement_accepted": true})
		response := httptest.NewRecorder()
		routes.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body)))
		var result struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		status := http.StatusUnauthorized
		if i == 1 || i == 2 {
			status = http.StatusBadRequest
		}
		if response.Code != status || result.Error != "验证码错误" {
			t.Fatalf("第%d次校验：status=%d body=%s", i+1, response.Code, response.Body.String())
		}
	}
}
