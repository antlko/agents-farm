package store

import (
	"context"
	"encoding/json"
	"time"
)

// Services (migration 0015, protocol revision 9). A service belongs to a project or
// to a worker. The value of a secret field is never in the fields column: it is sealed
// in service_secrets (crypt.ServiceAAD(serviceID, key)).

// Service types.
const (
	ServiceExternal = "external"
	ServiceStarted  = "started"
)

// ServiceFieldRec is one field of an existing service as stored. Value is "" for a secret.
type ServiceFieldRec struct {
	Key    string `json:"key"`
	Env    string `json:"env"`
	Secret bool   `json:"secret"`
	Value  string `json:"value"`
}

// Service is a row of services.
type Service struct {
	ID        int64     `db:"id"`
	ProjectID *int64    `db:"project_id"`
	WorkerID  *int64    `db:"worker_id"`
	Name      string    `db:"name"`
	Type      string    `db:"type"`
	Kind      string    `db:"kind"`
	Note      string    `db:"note"`
	FieldsRaw []byte    `db:"fields"`
	Compose   string    `db:"compose"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// Fields decodes the stored fields (never nil; a damaged column gives none).
func (s Service) Fields() []ServiceFieldRec {
	var f []ServiceFieldRec
	_ = json.Unmarshal(s.FieldsRaw, &f)
	if f == nil {
		f = []ServiceFieldRec{}
	}
	return f
}

// SetFields encodes fields for storing. The value of a secret field is dropped here,
// so a secret can never reach the column.
func (s *Service) SetFields(fields []ServiceFieldRec) {
	out := make([]ServiceFieldRec, len(fields))
	copy(out, fields)
	for i := range out {
		if out[i].Secret {
			out[i].Value = ""
		}
	}
	s.FieldsRaw, _ = json.Marshal(out)
}

// ServiceSecret is a row of service_secrets.
type ServiceSecret struct {
	ServiceID int64  `db:"service_id"`
	Key       string `db:"key"`
	ValueEnc  []byte `db:"value_enc"`
}

// ProjectWorkerService says a project switched the worker service Name on.
type ProjectWorkerService struct {
	ProjectID int64  `db:"project_id"`
	Name      string `db:"name"`
}

const serviceOrder = ` ORDER BY lower(name), id`

// AllServices lists every service of every owner.
func (q Q) AllServices(ctx context.Context) ([]Service, error) {
	return many[Service](ctx, q.db, `SELECT `+cols[Service]()+` FROM services`+serviceOrder)
}

// ServicesOfProject lists the services a project owns.
func (q Q) ServicesOfProject(ctx context.Context, projectID int64) ([]Service, error) {
	return many[Service](ctx, q.db, `SELECT `+cols[Service]()+` FROM services WHERE project_id=$1`+serviceOrder, projectID)
}

// ServicesOfWorker lists the services a worker owns.
func (q Q) ServicesOfWorker(ctx context.Context, workerID int64) ([]Service, error) {
	return many[Service](ctx, q.db, `SELECT `+cols[Service]()+` FROM services WHERE worker_id=$1`+serviceOrder, workerID)
}

// ServiceByID returns ErrNotFound when there is none.
func (q Q) ServiceByID(ctx context.Context, id int64) (Service, error) {
	return one[Service](ctx, q.db, `SELECT `+cols[Service]()+` FROM services WHERE id=$1`, id)
}

// CreateService inserts s (ID, CreatedAt and UpdatedAt are set here). Exactly one of
// ProjectID and WorkerID must be set. ErrDuplicate: the owner has the name already.
func (q Q) CreateService(ctx context.Context, s Service, now time.Time) (Service, error) {
	if s.FieldsRaw == nil {
		s.SetFields(nil)
	}
	return one[Service](ctx, q.db, `INSERT INTO services (project_id, worker_id, name, type, kind, note, fields, compose, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9) RETURNING `+cols[Service](),
		s.ProjectID, s.WorkerID, s.Name, s.Type, s.Kind, s.Note, s.FieldsRaw, s.Compose, now)
}

// UpdateService replaces name, kind, note, fields and compose. The owner and the type
// never change. ErrNotFound: no such service; ErrDuplicate: the owner has the name.
func (q Q) UpdateService(ctx context.Context, s Service, now time.Time) (Service, error) {
	if s.FieldsRaw == nil {
		s.SetFields(nil)
	}
	return one[Service](ctx, q.db, `UPDATE services SET name=$2, kind=$3, note=$4, fields=$5, compose=$6, updated_at=$7
		WHERE id=$1 RETURNING `+cols[Service](), s.ID, s.Name, s.Kind, s.Note, s.FieldsRaw, s.Compose, now)
}

// DeleteService removes a service and its secrets; false when there was none.
func (q Q) DeleteService(ctx context.Context, id int64) (bool, error) {
	n, err := exec(ctx, q.db, `DELETE FROM services WHERE id=$1`, id)
	return n > 0, err
}

// DeleteServicesOfWorker removes the services of a worker. Workers are revoked, not
// deleted, so the foreign key never does this.
func (q Q) DeleteServicesOfWorker(ctx context.Context, workerID int64) error {
	_, err := exec(ctx, q.db, `DELETE FROM services WHERE worker_id=$1`, workerID)
	return err
}

// ServiceSecrets lists the sealed secrets of one service.
func (q Q) ServiceSecrets(ctx context.Context, serviceID int64) ([]ServiceSecret, error) {
	return many[ServiceSecret](ctx, q.db, `SELECT `+cols[ServiceSecret]()+` FROM service_secrets WHERE service_id=$1 ORDER BY key`, serviceID)
}

// ServiceSecretsOf lists the sealed secrets of several services at once.
func (q Q) ServiceSecretsOf(ctx context.Context, serviceIDs []int64) ([]ServiceSecret, error) {
	return many[ServiceSecret](ctx, q.db, `SELECT `+cols[ServiceSecret]()+` FROM service_secrets WHERE service_id = ANY($1) ORDER BY service_id, key`, serviceIDs)
}

// PutServiceSecret saves (or replaces) the sealed value of a secret field.
func (q Q) PutServiceSecret(ctx context.Context, serviceID int64, key string, enc []byte) error {
	_, err := exec(ctx, q.db, `INSERT INTO service_secrets (service_id, key, value_enc) VALUES ($1,$2,$3)
		ON CONFLICT (service_id, key) DO UPDATE SET value_enc=EXCLUDED.value_enc`, serviceID, key, enc)
	return err
}

// DeleteServiceSecretsExcept removes the secrets of a service whose key is not in keep
// (a field that was deleted or is not secret any more).
func (q Q) DeleteServiceSecretsExcept(ctx context.Context, serviceID int64, keep []string) error {
	if keep == nil {
		keep = []string{}
	}
	_, err := exec(ctx, q.db, `DELETE FROM service_secrets WHERE service_id=$1 AND NOT (key = ANY($2))`, serviceID, keep)
	return err
}

// AllProjectWorkerServices lists every (project, worker service name) that is switched on.
func (q Q) AllProjectWorkerServices(ctx context.Context) ([]ProjectWorkerService, error) {
	return many[ProjectWorkerService](ctx, q.db, `SELECT `+cols[ProjectWorkerService]()+` FROM project_worker_services ORDER BY project_id, name`)
}

// SetProjectWorkerServices replaces the names a project switched on.
func (q Q) SetProjectWorkerServices(ctx context.Context, projectID int64, names []string) error {
	if names == nil {
		names = []string{}
	}
	if _, err := exec(ctx, q.db, `DELETE FROM project_worker_services WHERE project_id=$1 AND NOT (name = ANY($2))`, projectID, names); err != nil {
		return err
	}
	_, err := exec(ctx, q.db, `INSERT INTO project_worker_services (project_id, name) SELECT $1, n FROM unnest($2::text[]) AS n
		ON CONFLICT DO NOTHING`, projectID, names)
	return err
}

// RenameProjectWorkerService moves the switched-on name of every project from oldName
// to newName (a project that has newName already just loses oldName).
func (q Q) RenameProjectWorkerService(ctx context.Context, oldName, newName string) error {
	if oldName == newName {
		return nil
	}
	if _, err := exec(ctx, q.db, `INSERT INTO project_worker_services (project_id, name)
		SELECT project_id, $2 FROM project_worker_services WHERE name=$1 ON CONFLICT DO NOTHING`, oldName, newName); err != nil {
		return err
	}
	_, err := exec(ctx, q.db, `DELETE FROM project_worker_services WHERE name=$1`, oldName)
	return err
}

// SecretName is the name of a project secret (never its value).
type SecretName struct {
	ProjectID int64  `db:"project_id"`
	Name      string `db:"name"`
}

// AllSecretNames lists the names of every project's secrets, for the services that
// reference a project secret as ${NAME}.
func (q Q) AllSecretNames(ctx context.Context) ([]SecretName, error) {
	return many[SecretName](ctx, q.db, `SELECT `+cols[SecretName]()+` FROM secrets ORDER BY project_id, name`)
}
