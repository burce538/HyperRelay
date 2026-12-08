package agent

import (
	"errors"
	"github.com/sirupsen/logrus"
	"hyperrelay/pkg/diagnostics"
)

func (a *Agent) checkpointTraffic() {
	j := a.journal()
	if j == nil {
		return
	}
	reports := a.portMgr.CollectTrafficReports()
	if err := j.checkpoint(reports); err != nil {
		if diagnostics.Enabled.Load() {
			j.observed.checkpointErrors.Add(1)
		}
		var committed journalCommitError
		if !errors.As(err, &committed) {
			for _, item := range reports {
				a.portMgr.addTraffic(item.RuleID, item.Bytes)
			}
		}
		logrus.Error("流量检查点写入或同步失败；尚未可靠保存的数据仍有进程退出丢失风险")
	}
}
