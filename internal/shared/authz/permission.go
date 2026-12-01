// Package authz is the authorization vocabulary shared by every module: the
// permission catalog and the authenticated principal of a request.
//
// Code only ever asks "may this principal do X?". Which roles grant X is each
// tenant's own data, managed by the identity module.
package authz

import "slices"

// Permission is one thing a principal may be allowed to do.
type Permission string

// The catalog is fixed in code and grows with each module. Codes are stored
// in tenants' role definitions, so an existing code is never renamed.
const (
	TaskCreate           Permission = "task.create"
	TaskAssign           Permission = "task.assign"
	TaskReadSubtree      Permission = "task.read.subtree"
	TaskSubmitTest       Permission = "task.submit_test"
	TaskVerify           Permission = "task.verify"
	ProgramImport        Permission = "program.import"
	AnnouncementPublish  Permission = "announcement.publish"
	QMSIssueCreate       Permission = "qms.issue.create"
	QMSIssueReadSubtree  Permission = "qms.issue.read.subtree"
	QMSIssueManage       Permission = "qms.issue.manage"
	ChecklistSubmit      Permission = "checklist.submit"
	UserProvisionChild   Permission = "user.provision.child"
	RoleManage           Permission = "role.manage"
	ContractorSelfRead   Permission = "contractor.self.read"
	PilgrimRequestCreate Permission = "pilgrim.request.create"
	TopologyManage       Permission = "topology.manage"
	SeasonManage         Permission = "season.manage"
	SLAManage            Permission = "sla.manage"
	MediaUpload          Permission = "media.upload"
	QRManage             Permission = "qr.manage"
)

// PermissionInfo describes a catalog entry to role administrators.
type PermissionInfo struct {
	Code        Permission
	Description string
}

var catalog = []PermissionInfo{
	{TaskCreate, "Create classified tasks (GPM): Cahiziye, Imtithal, Q&Q, custom, announcement."},
	{TaskAssign, "Assign and reassign tasks (GPM)."},
	{TaskReadSubtree, "Read the tasks of the own subtree."},
	{TaskSubmitTest, "Attach evidence and mark a task ready to test."},
	{TaskVerify, "Verify a ready-to-test task in the field and mark it done."},
	{ProgramImport, "Import Cahiziye plans and spawn Imtithal checklists."},
	{AnnouncementPublish, "Publish announcements to the own scope."},
	{QMSIssueCreate, "Open a QMS issue with photo evidence."},
	{QMSIssueReadSubtree, "Read QMS issues in the own subtree."},
	{QMSIssueManage, "Acknowledge, progress, resolve, reject or close QMS issues, and confirm their classification."},
	{ChecklistSubmit, "Submit checklist results."},
	{UserProvisionChild, "Create users below the own level, within the own scope."},
	{RoleManage, "Manage roles and their permissions."},
	{ContractorSelfRead, "Read the own contractor's components and issues."},
	{PilgrimRequestCreate, "Submit pilgrim requests."},
	{TopologyManage, "Create, change and remove the sectors, regions, camps and tents of the own scope."},
	{SeasonManage, "Open, change and close seasons."},
	{SLAManage, "Manage SLA profiles for the company."},
	{MediaUpload, "Request presigned uploads for photos, documents and labels."},
	{QRManage, "Issue and revoke location-aware QR labels and site assets."},
}

// Catalog returns every permission the product knows, in a stable order.
func Catalog() []PermissionInfo { return slices.Clone(catalog) }

// Known reports whether p is in the catalog.
func Known(p Permission) bool {
	return slices.ContainsFunc(catalog, func(info PermissionInfo) bool { return info.Code == p })
}
