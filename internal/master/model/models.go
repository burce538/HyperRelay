package model

import (
	"time"
)

// KV 键值存储 (例如 dbver, 系统参数)
type KV struct {
	Key   string `gorm:"column:key;primaryKey;unique" json:"key"`
	Value string `gorm:"column:value" json:"value"`
}

func (KV) TableName() string { return "kvs" }

// Log 系统操作与业务日志
type Log struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at"`
	Level     string    `gorm:"column:level" json:"level"`
	Context   string    `gorm:"column:context" json:"context"`
	Message   string    `gorm:"column:message" json:"message"`
	Data      string    `gorm:"column:data" json:"data"`
}

func (Log) TableName() string { return "logs" }

// User 用户主体
type User struct {
	ID              uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt       time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt       time.Time `gorm:"column:updated_at" json:"updated_at"`
	Username        string    `gorm:"column:username;unique" json:"username"`
	Password        string    `gorm:"column:password" json:"-"`
	Balance         string    `gorm:"column:balance;default:'0.00'" json:"balance"`
	AffBalance      string    `gorm:"column:aff_balance;default:'0.00'" json:"aff_balance"`
	Inviter         int64     `gorm:"column:inviter" json:"inviter"`
	InviteConfig    string    `gorm:"column:invite_config" json:"invite_config"`
	InviteCode      string    `gorm:"column:invite_code" json:"invite_code"`
	PlanID          int64     `gorm:"column:plan_id" json:"plan_id"`
	GroupID         int64     `gorm:"column:group_id;default:1" json:"group_id"`
	MaxRules        int64     `gorm:"column:max_rules" json:"max_rules"`
	SpeedLimit      int64     `gorm:"column:speed_limit" json:"speed_limit"`
	IPLimit         int64     `gorm:"column:ip_limit" json:"ip_limit"`
	ConnectionLimit int64     `gorm:"column:connection_limit" json:"connection_limit"`
	TrafficEnable   int64     `gorm:"column:traffic_enable;not null;default:0" json:"traffic_enable"`
	TrafficUsed     int64     `gorm:"column:traffic_used;not null;default:0" json:"traffic_used"`
	Expire          int64     `gorm:"column:expire;not null;default:0" json:"expire"`
	AutoRenew       bool      `gorm:"column:auto_renew" json:"auto_renew"`
	Banned          bool      `gorm:"column:banned" json:"banned"`
	Admin           bool      `gorm:"column:admin" json:"admin"`
	AllowDevice     bool      `gorm:"column:allow_device" json:"allow_device"`
	TelegramID         int64     `gorm:"column:telegram_id" json:"telegram_id"`
	TOTPSecret         string    `gorm:"column:totp_secret;not null;default:''" json:"-"`
	TOTPEnabled        bool      `gorm:"column:totp_enabled;not null;default:false" json:"totp_enabled"`
	TOTPRecoveryHashes string    `gorm:"column:totp_recovery_hashes;not null;default:''" json:"-"`
	Note               string    `gorm:"column:note" json:"note"`

	GroupName  string `gorm:"-" json:"group_name"`
	PlanName   string `gorm:"-" json:"plan_name"`
	RenewPrice string `gorm:"-" json:"renew_price"`
	UsedRules  int64  `gorm:"-" json:"used_rules"`
}

func (User) TableName() string { return "users" }

// UserSession 用户会话凭据
type UserSession struct {
	ID          uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt   time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at" json:"updated_at"`
	UID         int64     `gorm:"column:uid" json:"uid"`
	Token       string    `gorm:"column:token;unique" json:"token"`
	TokenExpire int64     `gorm:"column:token_expire" json:"token_expire"`
}

func (UserSession) TableName() string { return "user_sessions" }

// ForwardRule 转发规则
type ForwardRule struct {
	ID               uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt        time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt        time.Time `gorm:"column:updated_at" json:"updated_at"`
	Name             string    `gorm:"column:name" json:"name"`
	UID              int64     `gorm:"column:uid" json:"uid"`
	Paused           bool      `gorm:"column:paused;not null;default:false" json:"paused"`
	ListenPort       int       `gorm:"column:listen_port" json:"listen_port"`
	DeviceGroupIn    int64     `gorm:"column:device_group_in" json:"device_group_in"`
	DeviceGroupOut   int64     `gorm:"column:device_group_out" json:"device_group_out"`
	BillingRemainder string    `gorm:"column:billing_remainder;not null;default:''" json:"-"`
	TrafficUsed      int64     `gorm:"column:traffic_used;not null;default:0" json:"traffic_used"`
	Config           string    `gorm:"column:config" json:"config"`
	Status           string    `gorm:"column:status" json:"status"`
}

func (ForwardRule) TableName() string { return "forward_rules" }

// DeviceGroup 节点设备组
type DeviceGroup struct {
	ID              uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt       time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt       time.Time `gorm:"column:updated_at" json:"updated_at"`
	Name            string    `gorm:"column:name" json:"name"`
	Type            string    `gorm:"column:type" json:"type"` // "in", "out", "tunnel"
	Token           string    `gorm:"column:token" json:"token"`
	UID             int64     `gorm:"column:uid" json:"uid"`
	Ratio           string    `gorm:"column:ratio;default:'1.0'" json:"ratio"`
	EnableForGID    string    `gorm:"column:enable_for_gid" json:"enable_for_gid"`
	TrafficUsed     int64     `gorm:"column:traffic_used;not null;default:0" json:"traffic_used"`
	ConnectHost     string    `gorm:"column:connect_host" json:"connect_host"`
	PortRange       string    `gorm:"column:port_range" json:"port_range"`
	AllowedOut      string    `gorm:"column:allowed_out" json:"allowed_out"`
	Config          string    `gorm:"column:config" json:"config"`
	DownSec         int       `gorm:"column:down_sec;default:30" json:"down_sec"`
	FallbackGroup   int64     `gorm:"column:fallback_group" json:"fallback_group"`
	AllowedIn       string    `gorm:"column:allowed_in" json:"allowed_in"`
	Note            string    `gorm:"column:note" json:"note"`
	ShowOrder          int       `gorm:"column:show_order;default:0" json:"show_order"`
	HideStatus         int       `gorm:"column:hide_status;default:0" json:"hide_status"`
	AllowStreamReplace bool      `gorm:"column:allow_stream_replace;not null;default:false" json:"-"`
	DisplayProtocol    string    `gorm:"-" json:"display_protocol,omitempty"`
}

func (DeviceGroup) TableName() string { return "device_groups" }

// Order 订单记录
type Order struct {
	ID             uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt      time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at" json:"updated_at"`
	Type           string    `gorm:"column:type" json:"type"`
	UID            int64     `gorm:"column:uid" json:"uid"`
	Amount         string    `gorm:"column:amount" json:"amount"`
	Message        string    `gorm:"column:message" json:"message"`
	Status         string    `gorm:"column:status" json:"status"`
	OrderNo        string    `gorm:"column:order_no;unique" json:"order_no"`
	OpenTime       int64     `gorm:"column:open_time" json:"open_time"`
	PaidTime       int64     `gorm:"column:paid_time" json:"paid_time"`
	PaymentGateway string    `gorm:"not null;default:''" json:"-"`
	PaymentPID     string    `gorm:"not null;default:''" json:"-"`
	PaymentAmount  string    `gorm:"not null;default:''" json:"-"`
	PaymentURL     string    `gorm:"not null;default:''" json:"-"`
}

func (Order) TableName() string { return "orders" }

// UserGroup 用户权限组
type UserGroup struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at"`
	Name      string    `gorm:"column:name" json:"name"`
	ShowOrder int       `gorm:"column:show_order" json:"show_order"`
}

func (UserGroup) TableName() string { return "user_groups" }

// Plan 商城套餐
type Plan struct {
	ID              uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt       time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt       time.Time `gorm:"column:updated_at" json:"updated_at"`
	Type            string    `gorm:"column:type" json:"type"`
	Name            string    `gorm:"column:name" json:"name"`
	Desc            string    `gorm:"column:desc" json:"desc"`
	Price           string    `gorm:"column:price" json:"price"`
	Multiple        int       `gorm:"column:multiple" json:"multiple"`
	ShowOrder       int       `gorm:"column:show_order" json:"show_order"`
	Hide            bool      `gorm:"column:hide;not null;default:false" json:"hide"`
	GroupID         int64     `gorm:"column:group_id;not null;default:1" json:"group_id"`
	MaxRules        int       `gorm:"column:max_rules;not null;default:0" json:"max_rules"`
	Traffic         int64     `gorm:"column:traffic;not null;default:0" json:"traffic"`
	SpeedLimit      int64     `gorm:"column:speed_limit;not null;default:0" json:"speed_limit"`
	IPLimit         int       `gorm:"column:ip_limit;not null;default:0" json:"ip_limit"`
	ConnectionLimit int       `gorm:"column:connection_limit;not null;default:0" json:"connection_limit"`
}

func (Plan) TableName() string { return "plans" }

// RedeemCode 卡密兑换码
type RedeemCode struct {
	ID            uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt     time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt     time.Time `gorm:"column:updated_at" json:"updated_at"`
	Code          string    `gorm:"column:code;unique" json:"code"`
	Count         int       `gorm:"column:count" json:"count"`
	PlanID        int64     `gorm:"column:plan_id" json:"plan_id"`
	DiscountRatio string    `gorm:"column:discount_ratio" json:"discount_ratio"`
}

func (RedeemCode) TableName() string { return "redeem_codes" }

// Statistic 统计指标
type Statistic struct {
	Type   string  `gorm:"column:type;primaryKey;not null" json:"type"`
	Key    string  `gorm:"column:key;primaryKey;not null" json:"key"`
	Time   int64   `gorm:"column:time;primaryKey;not null;index:idx_statistics_time" json:"time"`
	Number float64 `gorm:"column:number;not null" json:"number"`
}

func (Statistic) TableName() string { return "statistics" }

// AffiliateLog 邀请返利流水
type AffiliateLog struct {
	ID         uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt  time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at" json:"updated_at"`
	Type       string    `gorm:"column:type" json:"type"`
	UID        int64     `gorm:"column:uid" json:"uid"`
	Amount     string    `gorm:"column:amount" json:"amount"`
	Message    string    `gorm:"column:message" json:"message"`
	Status     string    `gorm:"column:status" json:"status"`
	TelegramID int64     `gorm:"column:telegram_id" json:"telegram_id"`

	OpenTime int64 `gorm:"-" json:"open_time"`
	PaidTime int64 `gorm:"-" json:"paid_time"`
}

func (AffiliateLog) TableName() string { return "affiliate_logs" }

// UserNotificationSetting 用户通知选项
type UserNotificationSetting struct {
	UID     int64  `gorm:"column:uid;primaryKey;not null" json:"uid"`
	MsgType string `gorm:"column:msg_type;primaryKey;not null" json:"msg_type"`
	Channel int    `gorm:"column:channel;primaryKey;not null" json:"channel"`
	Mode    int    `gorm:"column:mode" json:"mode"`
	List    string `gorm:"column:list" json:"list"`
}

func (UserNotificationSetting) TableName() string { return "user_notification_settings" }

// ChainOutbound 链式代理出口跳板
type ChainOutbound struct {
	GroupID uint `gorm:"column:group_id;primaryKey;not null" json:"group_id"`
	Seq     int  `gorm:"column:seq;primaryKey;not null" json:"seq"`
	ThisHop int  `gorm:"column:this_hop;not null" json:"this_hop"`
	NextHop int  `gorm:"column:next_hop;not null" json:"next_hop"`
	Mux     bool `gorm:"column:mux" json:"mux"`
}

func (ChainOutbound) TableName() string { return "chain_outbounds" }

// ForwardRuleFolder 规则文件夹
type ForwardRuleFolder struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at"`
	UID       int64     `gorm:"column:uid" json:"uid"`
	Name      string    `gorm:"column:name;not null" json:"name"`
}

func (ForwardRuleFolder) TableName() string { return "forward_rule_folders" }

// ForwardRuleFolderRel 规则与文件夹关联
type ForwardRuleFolderRel struct {
	FolderID uint `gorm:"column:folder_id;primaryKey" json:"folder_id"`
	RuleID   uint `gorm:"column:rule_id;primaryKey" json:"rule_id"`
}

func (ForwardRuleFolderRel) TableName() string { return "forward_rule_folder_rels" }

// DeviceGroupFolder 设备组文件夹
type DeviceGroupFolder struct {
	ID        uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at" json:"updated_at"`
	Name      string    `gorm:"column:name;not null" json:"name"`
}

func (DeviceGroupFolder) TableName() string { return "device_group_folders" }

// DeviceGroupFolderRel 设备组与文件夹关联
type DeviceGroupFolderRel struct {
	FolderID  uint `gorm:"column:folder_id;primaryKey" json:"folder_id"`
	DGID      uint `gorm:"column:dg_id;primaryKey" json:"dg_id"`
	ShowOrder int  `gorm:"column:show_order" json:"show_order"`
}

func (DeviceGroupFolderRel) TableName() string { return "device_group_folder_rels" }

// AuditLog 管理员高危操作审计日志
type AuditLog struct {
	ID            uint      `gorm:"primaryKey;autoIncrement" json:"id"`
	CreatedAt     time.Time `gorm:"column:created_at;index" json:"created_at"`
	AdminID       uint      `gorm:"column:admin_id;index" json:"admin_id"`
	AdminUsername string    `gorm:"column:admin_username;index" json:"admin_username"`
	Action        string    `gorm:"column:action;index" json:"action"`
	TargetType    string    `gorm:"column:target_type" json:"target_type"`
	TargetID      string    `gorm:"column:target_id" json:"target_id"`
	Detail        string    `gorm:"column:detail" json:"detail"`
	IP            string    `gorm:"column:ip" json:"ip"`
}

func (AuditLog) TableName() string { return "audit_logs" }

// AllModels 返回需要自动迁移的所有模型切片
func AllModels() []interface{} {
	return []interface{}{
		&KV{},
		&TrafficStream{},
		&TrafficInbox{},
		&Log{},
		&AuditLog{},
		&User{},
		&UserSession{},
		&ForwardRule{},
		&DeviceGroup{},
		&Order{},
		&UserGroup{},
		&Plan{},
		&RedeemCode{},
		&Statistic{},
		&AffiliateLog{},
		&UserNotificationSetting{},
		&ChainOutbound{},
		&ForwardRuleFolder{},
		&ForwardRuleFolderRel{},
		&DeviceGroupFolder{},
		&DeviceGroupFolderRel{},
	}
}
