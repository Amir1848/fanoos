package device

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/amir1848/fanoos/internal/app/auth"
	"github.com/amir1848/fanoos/internal/app/environment"
	"github.com/amir1848/fanoos/utils/dbutils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Only expose the state fields the dashboard needs. The relay_states view
// also reflects a controller's Last Will, even without a new relay message.
type streamState struct {
	EnvironmentID int64 `json:"environmentId"`
	DeviceID      int64 `json:"deviceId"`
	DeviceType    int   `json:"deviceType"`
	Known         bool  `json:"known"`
	Online        bool  `json:"online"`
	On            bool  `json:"on"`
	Ts            int64 `json:"ts"`
}

func readStates(db *gorm.DB, id int64) ([]streamState, error) {
	rows := []streamState{}
	err := db.Raw(`
 SELECT d.environment_id, d.id AS device_id, d.device_type,
        coalesce(r.device_guid,c.device_guid) IS NOT NULL AS known,
        coalesce(r.online,c.online,false) AS online,
        coalesce(r.is_on,false) AS "on", coalesce(r.ts,c.ts,0) AS ts
 FROM devices d
 LEFT JOIN relay_states r ON d.device_type=? AND r.device_guid=d.guid
 LEFT JOIN device_states c ON d.device_type=? AND c.device_guid=d.guid
 WHERE d.environment_id=? AND d.device_type IN (?,?) ORDER BY d.id`,
		TypeLight, TypeController, id, TypeLight, TypeController).Scan(&rows).Error
	return rows, err
}

// A generation is a single shared wake-up signal, not a backlog of frames.
// Slow subscribers skip intermediate transitions and read the latest state.
// The notification lock never covers SQL or a socket write.
type stateFeed struct {
	users   int
	changed chan struct{}
	readMu  sync.Mutex
	loaded  chan struct{}
	rows    []streamState
}

var feeds = struct {
	sync.Mutex
	active map[int64]*stateFeed
}{active: make(map[int64]*stateFeed)}

func subscribe(id int64) (*stateFeed, func()) {
	feeds.Lock()
	defer feeds.Unlock()
	f := feeds.active[id]
	if f == nil {
		f = &stateFeed{changed: make(chan struct{})}
		feeds.active[id] = f
	}
	f.users++
	return f, func() {
		feeds.Lock()
		defer feeds.Unlock()
		f.users--
		if f.users == 0 {
			delete(feeds.active, id)
		}
	}
}

// NotifyStateChange is called only after commit. Zero invalidates all active
// environments for infrequent topology edits involving multiple devices.
func NotifyStateChange(id int64) {
	feeds.Lock()
	defer feeds.Unlock()
	for env, f := range feeds.active {
		if id == 0 || id == env {
			close(f.changed)
			f.changed = make(chan struct{})
		}
	}
}

func (f *stateFeed) latest(ctx context.Context, id int64, initial bool) ([]streamState, chan struct{}, error) {
	f.readMu.Lock()
	defer f.readMu.Unlock()
	// Capture the signal BEFORE reading so an overlapping update always wakes us.
	feeds.Lock()
	signal := f.changed
	feeds.Unlock()
	if initial || f.loaded != signal {
		query, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		rows, err := readStates(dbutils.GetDB().WithContext(query), id)
		if err != nil {
			return nil, nil, err
		}
		f.rows, f.loaded = rows, signal
	}
	return f.rows, signal, nil
}

func streamEnvironment(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Query("environmentId"), 10, 32)
	if err != nil || id < 1 {
		c.AbortWithStatus(http.StatusBadRequest)
		return 0, false
	}
	// The existing environments.manage permission grants access to all homes.
	var exists bool
	if err := dbutils.GetDB().WithContext(c.Request.Context()).Raw(
		"SELECT EXISTS(SELECT 1 FROM environments WHERE id=?)", id).Scan(&exists).Error; err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return 0, false
	}
	if !exists {
		c.AbortWithStatus(http.StatusNotFound)
		return 0, false
	}
	c.Header("Cache-Control", "no-store, no-transform")
	return id, true
}

func deviceSnapshot(c *gin.Context) {
	id, ok := streamEnvironment(c)
	if !ok {
		return
	}
	rows, err := readStates(dbutils.GetDB().WithContext(c.Request.Context()), id)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.JSON(http.StatusOK, rows)
}

func sendEvent(w http.ResponseWriter, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	frame := append([]byte("event: "+name+"\ndata: "), data...)
	frame = append(frame, '\n', '\n')
	control := http.NewResponseController(w)
	if control.SetWriteDeadline(time.Now().Add(5*time.Second)) == nil {
		defer control.SetWriteDeadline(time.Time{})
	}
	if _, err := w.Write(frame); err != nil {
		return err
	}
	return control.Flush()
}

// Sorted immutable slices let each subscriber compare against its last
// successful delivery without keeping a per-client copy of every device.
func sendChanges(w http.ResponseWriter, prev, next []streamState) error {
	if len(prev) != len(next) {
		return sendEvent(w, "snapshot", next)
	}
	for i, row := range next {
		if row.DeviceID != prev[i].DeviceID {
			return sendEvent(w, "snapshot", next)
		}
	}
	for i, row := range next {
		if row != prev[i] {
			if err := sendEvent(w, "state", row); err != nil {
				return err
			}
		}
	}
	return nil
}

func deviceEvents(c *gin.Context) {
	id, ok := streamEnvironment(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	feed, release := subscribe(id)
	defer release()
	prev, changed, err := feed.latest(ctx, id, true)
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("X-Accel-Buffering", "no")
	if sendEvent(c.Writer, "snapshot", prev) != nil {
		return
	}
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if !auth.StillAuthorized(c, environment.ResourceManage) {
				sendEvent(c.Writer, "reauth", nil)
				return
			}
			if sendEvent(c.Writer, "ping", nil) != nil {
				return
			}
		case <-changed:
			next, signal, err := feed.latest(ctx, id, false)
			if err != nil || sendChanges(c.Writer, prev, next) != nil {
				return
			}
			prev, changed = next, signal
		}
	}
}
