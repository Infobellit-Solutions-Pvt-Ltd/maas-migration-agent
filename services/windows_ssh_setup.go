package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

var ErrWindowsSSHDisabled = errors.New("the Windows SSH setup is not configured")
var ErrWindowsSSHBusy = errors.New("another Windows SSH setup is running")
var ErrWindowsSSHNotSaved = errors.New("could not save completed Windows SSH setup evidence")

type WindowsSSHDeployer interface {
	Configuration() models.WindowsSSHConfiguration
	Deploy(context.Context, models.WindowsSSHSetupInput) (models.WindowsSSHSetup, error)
}
type WindowsSSHHistory interface {
	Append(context.Context, models.WindowsSSHSetup) error
	List(context.Context, string, []models.ClassicServerReference) ([]models.WindowsSSHSetup, error)
}

type WindowsSSHSetupService struct {
	snapshots ClassicPrecheckSnapshots
	history   WindowsSSHHistory
	deployer  WindowsSSHDeployer
	active    chan struct{}
}

func NewWindowsSSHSetupService(snapshots ClassicPrecheckSnapshots, history WindowsSSHHistory, deployer WindowsSSHDeployer) *WindowsSSHSetupService {
	return &WindowsSSHSetupService{snapshots: snapshots, history: history, deployer: deployer, active: make(chan struct{}, 1)}
}

func ValidateWindowsSSHSetup(input *models.WindowsSSHSetupInput) error {
	var err error
	input.CloudUserID, err = utils.CanonicalUUID(input.CloudUserID)
	if err != nil {
		return stores.ErrInvalidInput
	}
	input.InventoryPageID, err = utils.CanonicalUUID(input.InventoryPageID)
	if err != nil {
		return stores.ErrInvalidInput
	}
	if input.WinRMPort == 0 {
		input.WinRMPort = 5986
	}
	if input.SSHPort == 0 {
		input.SSHPort = 2222
	}
	if input.ServerID <= 0 || (input.ServerType != "virtual" && input.ServerType != "bare_metal") || !utils.ValidSourceAddress(input.ExpectedAddress) || input.WinRMPort < 1 || input.WinRMPort > 65535 || input.SSHPort < 1 || input.SSHPort > 65535 || !input.Acknowledged {
		return stores.ErrInvalidInput
	}
	if strings.TrimSpace(input.Username) == "" || len(input.Username) > 256 || strings.ContainsAny(input.Username, "\x00\r\n\"/@") || len(strings.Split(input.Username, "\\")) > 2 || input.Password == "" || len(input.Password) > 1024 || strings.ContainsAny(input.Password, "\x00\r\n\"") || strings.HasSuffix(input.Password, "\\") {
		return stores.ErrInvalidInput
	}
	return nil
}

func (s *WindowsSSHSetupService) page(ctx context.Context, cloudID, pageID string) (models.ClassicInventoryPage, error) {
	if _, err := utils.CanonicalUUID(cloudID); err != nil {
		return models.ClassicInventoryPage{}, stores.ErrInvalidInput
	}
	if _, err := utils.CanonicalUUID(pageID); err != nil {
		return models.ClassicInventoryPage{}, stores.ErrInvalidInput
	}
	if err := s.snapshots.ActiveCloudUser(ctx, cloudID); err != nil {
		return models.ClassicInventoryPage{}, err
	}
	page, err := s.snapshots.GetSnapshot(ctx, cloudID, pageID)
	if errors.Is(err, stores.ErrNotFound) {
		err = stores.ErrConflict
	}
	return page, err
}

func (s *WindowsSSHSetupService) Run(ctx context.Context, input models.WindowsSSHSetupInput) (*models.WindowsSSHSetup, error) {
	if err := ValidateWindowsSSHSetup(&input); err != nil {
		return nil, err
	}
	if s.deployer == nil {
		return nil, ErrWindowsSSHDisabled
	}
	approval := s.deployer.Configuration()
	if !approval.Configured {
		return nil, ErrWindowsSSHDisabled
	}
	if input.InstallerSHA256 != approval.InstallerSHA256 || input.Fingerprint != approval.Fingerprint {
		return nil, stores.ErrConflict
	}
	select {
	case s.active <- struct{}{}:
		defer func() { <-s.active }()
	default:
		return nil, ErrWindowsSSHBusy
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	page, err := s.page(ctx, input.CloudUserID, input.InventoryPageID)
	if err != nil {
		return nil, err
	}
	found := false
	for _, server := range page.Servers {
		if server.ID != nil && *server.ID == input.ServerID && server.Type == input.ServerType && matchesInventoryAddress(server, input.ExpectedAddress) {
			found = true
			break
		}
	}
	if !found {
		return nil, stores.ErrConflict
	}
	id, err := utils.NewUUID()
	if err != nil {
		return nil, errors.New("unable to initialize Windows SSH setup")
	}
	started := time.Now().UTC()
	result, err := s.deployer.Deploy(ctx, input)
	if err != nil {
		return nil, err
	}
	result.ID = id
	result.CloudUserID = input.CloudUserID
	result.InventoryPageID = input.InventoryPageID
	result.ClassicServerReference = input.ClassicServerReference
	result.Address = input.ExpectedAddress
	result.WinRMPort = input.WinRMPort
	result.SSHPort = input.SSHPort
	result.StartedAt = started
	result.CompletedAt = time.Now().UTC()
	result.MatchesCurrentAddress = true
	if err := s.history.Append(ctx, result); err != nil {
		return nil, ErrWindowsSSHNotSaved
	}
	return &result, nil
}

func (s *WindowsSSHSetupService) List(ctx context.Context, cloudID, pageID string) (models.WindowsSSHSetups, error) {
	empty := models.WindowsSSHSetups{Items: []models.WindowsSSHSetup{}}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	page, err := s.page(ctx, cloudID, pageID)
	if err != nil {
		return empty, err
	}
	if s.deployer != nil {
		empty.Configuration = s.deployer.Configuration()
	}
	refs := make([]models.ClassicServerReference, 0, len(page.Servers))
	for _, server := range page.Servers {
		if server.ID != nil {
			refs = append(refs, models.ClassicServerReference{ServerType: server.Type, ServerID: *server.ID})
		}
	}
	items, err := s.history.List(ctx, cloudID, refs)
	if err != nil {
		return empty, err
	}
	for _, r := range items {
		for _, server := range page.Servers {
			if server.ID != nil && *server.ID == r.ServerID && server.Type == r.ServerType {
				r.MatchesCurrentAddress = matchesInventoryAddress(server, r.Address)
				empty.Items = append(empty.Items, r)
				break
			}
		}
	}
	return empty, nil
}
