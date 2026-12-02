package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"
)

const workerLockKey = "CONCAT('sparkstudio:', SHA1(DATABASE()))"

func lockProductionWorkers(ctx context.Context, pool *sql.DB, appEnv string) (*sql.Conn, error) {
	lockCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	connection, err := pool.Conn(lockCtx)
	if err != nil {
		return nil, fmt.Errorf("open worker lock connection: %w", err)
	}
	var locked sql.NullBool
	err = connection.QueryRowContext(lockCtx, "SELECT GET_LOCK("+workerLockKey+", 0)").Scan(&locked)
	if err == nil && locked.Valid && locked.Bool {
		return connection, nil
	}
	_ = connection.Close()
	if err != nil {
		return nil, fmt.Errorf("acquire worker lock: %w", err)
	}
	return nil, errors.New(appEnv + " workers already own this MySQL schema")
}

func watchProductionLock(ctx context.Context, connection *sql.Conn, stop context.CancelFunc) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			var held sql.NullBool
			err := connection.QueryRowContext(checkCtx, "SELECT IS_USED_LOCK("+workerLockKey+") = CONNECTION_ID()").Scan(&held)
			cancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil || !held.Valid || !held.Bool {
				log.Printf("lost the MySQL worker lock, shutting down: %v", err)
				stop()
				return
			}
		}
	}
}
