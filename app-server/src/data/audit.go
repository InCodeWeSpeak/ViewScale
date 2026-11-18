// Audit: the statements behind /api/audit: the trail.

package data

import (
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// AuditCols are a trail row's columns.
const AuditCols = "id,ts,connection_id,device_id,device_name,ip,actor_type,actor_email,actor_name,method,path,status,payload"

// AuditList is the trail from floor on, for who: all of it, or with deviceID,
// that Device's rows alone, without ip.
func AuditList(floor int64, deviceID string, who common.Viewer) common.ListOf {
	cols := AuditCols
	scope := []common.Expr{common.TableOf("ts>=", common.Bound(floor))}
	if deviceID != "" {
		cols = strings.Replace(cols, "ip,", "", 1)
		scope = append(scope, common.TableOf("device_id=", common.Bound(deviceID)))
	}
	return common.ListOf{Name: "audit", From: "audit", Cols: cols, Scope: scope, Sort: "ts", Desc: true, Viewer: who}
}
