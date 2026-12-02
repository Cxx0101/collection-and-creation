package httpapi

import (
	"encoding/json"
	"errors"
	"time"

	"sparkstudio/backend/internal/models"
)

const workflowDateTime = "2006-01-02T15:04"

var errWorkflowPastOnce = errors.New("单次执行时间必须晚于当前北京时间")

type workflowSchedule struct {
	Time            string `json:"time,omitempty"`
	Weekday         *int   `json:"weekday,omitempty"`
	DateTime        string `json:"dateTime,omitempty"`
	IntervalMinutes int    `json:"intervalMinutes,omitempty"`
}

func normalizeWorkflowSchedule(kind string, schedule workflowSchedule) (workflowSchedule, error) {
	switch kind {
	case "manual", "hourly":
		return workflowSchedule{}, nil
	case "daily", "weekly":
		if schedule.Time == "" {
			schedule.Time = "09:00"
		}
		clock, err := time.Parse("15:04", schedule.Time)
		if err != nil || clock.Format("15:04") != schedule.Time {
			return workflowSchedule{}, errors.New("请输入有效的执行时间（小时:分钟）")
		}
		if kind == "daily" {
			return workflowSchedule{Time: schedule.Time}, nil
		}
		if schedule.Weekday == nil {
			monday := int(time.Monday)
			schedule.Weekday = &monday
		}
		if *schedule.Weekday < 0 || *schedule.Weekday > 6 {
			return workflowSchedule{}, errors.New("请选择每周的执行日")
		}
		return workflowSchedule{Time: schedule.Time, Weekday: schedule.Weekday}, nil
	case "once":
		date, err := time.ParseInLocation(workflowDateTime, schedule.DateTime, workflowTimeZone)
		if err != nil || date.Format(workflowDateTime) != schedule.DateTime {
			return workflowSchedule{}, errors.New("请输入有效的单次执行日期和时间")
		}
		return workflowSchedule{DateTime: schedule.DateTime}, nil
	case "interval":
		if schedule.IntervalMinutes < 1 || schedule.IntervalMinutes > 30*24*60 {
			return workflowSchedule{}, errors.New("运行间隔应为 1 分钟至 30 天")
		}
		return workflowSchedule{IntervalMinutes: schedule.IntervalMinutes}, nil
	default:
		return workflowSchedule{}, errors.New("请选择支持的运行计划")
	}
}

func readWorkflowSchedule(row models.Workflow) (workflowSchedule, error) {
	var schedule workflowSchedule
	if row.ScheduleJSON != "" {
		if err := json.Unmarshal([]byte(row.ScheduleJSON), &schedule); err != nil {
			return schedule, err
		}
	}
	return normalizeWorkflowSchedule(row.Schedule, schedule)
}

func workflowOnceIsFuture(row models.Workflow, now time.Time) bool {
	if row.Schedule != "once" {
		return true
	}
	schedule, err := readWorkflowSchedule(row)
	if err != nil {
		return false
	}
	slot, _ := workflowScheduleSlot(row.Schedule, schedule, now, now)
	return slot.After(now)
}

func workflowScheduleSlot(kind string, schedule workflowSchedule, now, since time.Time) (time.Time, time.Duration) {
	now = now.In(workflowTimeZone)
	switch kind {
	case "daily", "weekly":
		clock, _ := time.Parse("15:04", schedule.Time)
		slot := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), 0, 0, workflowTimeZone)
		period := 24 * time.Hour
		if kind == "weekly" {
			slot = slot.AddDate(0, 0, -(int(now.Weekday())-*schedule.Weekday+7)%7)
			period *= 7
		}
		if now.Before(slot) {
			slot = slot.Add(-period)
		}
		return slot, period
	case "hourly":
		const period = 6 * time.Hour
		return time.Date(now.Year(), now.Month(), now.Day(), now.Hour()/6*6, 0, 0, 0, workflowTimeZone), period
	case "interval":
		period := time.Duration(schedule.IntervalMinutes) * time.Minute
		elapsed := now.Sub(since)
		if elapsed < period {
			return since, period
		}
		return since.Add(elapsed / period * period), period
	case "once":
		slot, _ := time.ParseInLocation(workflowDateTime, schedule.DateTime, workflowTimeZone)
		return slot, 0
	default:
		return time.Time{}, 0
	}
}

func workflowScheduleTimes(row models.Workflow, now time.Time) (due, next time.Time) {
	if !row.Enabled || row.ScheduleSince == nil {
		return
	}
	schedule, err := readWorkflowSchedule(row)
	if err != nil {
		return
	}
	since := *row.ScheduleSince
	slot, period := workflowScheduleSlot(row.Schedule, schedule, now, since)
	if slot.IsZero() {
		return
	}
	unused := row.LastScheduleAt == nil || row.LastScheduleAt.Before(slot)
	if slot.After(since) && unused {
		next = slot
		if !now.Before(slot) {
			due = slot
		}
	} else if period > 0 {
		next = slot.Add(period)
	}
	return
}
