// Package issue turns raw errors from WB and the exchange file into a short,
// human-readable problem with the actions the UI offers.
package issue

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"wbsync/internal/wbclient"
)

// Action codes understood by the UI.
const (
	ActionRetryNow = "retry_now"    // run a pass now (disabled while one is running)
	ActionCheckAcc = "check_access" // one read-only request to WB to test the token and access
	ActionCopyRPS  = "copy_rps"     // copy the setting that lowers the request rate
)

// Issue is what the status page shows as an alert.
type Issue struct {
	Severity string   `json:"severity"` // "error" or "warning"
	Code     string   `json:"code"`
	Title    string   `json:"title"`
	Message  string   `json:"message"`
	Actions  []string `json:"actions"`
	Raw      string   `json:"raw,omitempty"` // technical detail, shown collapsed
}

// FromError classifies an error from a WB call. It returns nil for a cancelled context.
func FromError(err error) *Issue {
	if err == nil || errors.Is(err, context.Canceled) {
		return nil
	}
	var apiErr *wbclient.APIError
	if !errors.As(err, &apiErr) {
		return &Issue{
			Severity: "error", Code: "network", Title: "Нет связи с Wildberries",
			Message: "Не удалось связаться с API WB. Проверьте интернет, DNS и прокси. Сервис будет повторять попытки сам.",
			Actions: []string{ActionCheckAcc, ActionRetryNow}, Raw: err.Error(),
		}
	}
	raw := err.Error()
	switch {
	case apiErr.Status == http.StatusTooManyRequests && strings.Contains(apiErr.Body, "banned"):
		return &Issue{
			Severity: "error", Code: "banned", Title: "Доступ к API заблокирован",
			Message: "WB заблокировал токен за повторные ошибки 429. Повторы сейчас продлевают блокировку. Не нажимайте «Повторить», пока блокировка не снята. Проверьте доступ, когда подозреваете, что она снята.",
			Actions: []string{ActionCheckAcc}, Raw: raw,
		}
	case apiErr.Status == http.StatusTooManyRequests:
		return &Issue{
			Severity: "warning", Code: "rate_limited", Title: "WB ограничил частоту запросов",
			Message: "Слишком много запросов за короткое время. Сервис сам ждёт и повторяет проход (пауза до 10 минут). Чтобы ограничение не возвращалось, уменьшите REQUESTS_PER_SECOND в .env (для песочницы 0.5) и перезапустите сервис.",
			Actions: []string{ActionCopyRPS, ActionRetryNow}, Raw: raw,
		}
	case apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden:
		return &Issue{
			Severity: "error", Code: "unauthorized", Title: "Токен не принят WB",
			Message: "WB отклонил токен. Проверьте WB_TOKEN в .env: он должен быть актуальным и без лишних пробелов.",
			Actions: []string{ActionCheckAcc}, Raw: raw,
		}
	case apiErr.Status == http.StatusNotFound:
		return &Issue{
			Severity: "error", Code: "not_found", Title: "Склад или метод не найден",
			Message: "WB не нашёл склад или адрес запроса. Проверьте ID складов в WB_WAREHOUSES в .env (склады должны быть FBS вашего продавца).",
			Actions: []string{ActionCheckAcc}, Raw: raw,
		}
	case apiErr.Status >= 500:
		return &Issue{
			Severity: "warning", Code: "server", Title: "Ошибка на стороне WB",
			Message: fmt.Sprintf("WB ответил ошибкой %d. Обычно это временно: сервис повторит проход сам.", apiErr.Status),
			Actions: []string{ActionRetryNow}, Raw: raw,
		}
	default:
		return &Issue{
			Severity: "error", Code: "rejected", Title: "WB отклонил запрос",
			Message: fmt.Sprintf("WB ответил %d и не принял остатки. Текст ответа ниже. Сервис повторит проход, пока запрос не пройдёт.", apiErr.Status),
			Actions: []string{ActionRetryNow}, Raw: raw,
		}
	}
}

// FileIssue describes why stock values come from the fallback instead of the file.
func FileIssue(err error) *Issue {
	if err == nil {
		return nil
	}
	return &Issue{
		Severity: "warning", Code: "file_fallback", Title: "Файл выгрузки не используется",
		Message: "Файл stocks.csv отсутствует или старше часа. Всем карточкам WB ставится остаток 1, чтобы они не выпали из выдачи. Положите свежую выгрузку в папку обмена.",
		Actions: []string{ActionRetryNow}, Raw: err.Error(),
	}
}
