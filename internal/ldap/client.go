package ldap

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/go-ldap/ldap/v3"
	"github.com/halladj/ldap-admin-tool/internal/config"
	"github.com/halladj/ldap-admin-tool/internal/types"
)

// ErrNotFound is returned (wrapped) when a user or group does not exist.
var ErrNotFound = errors.New("not found")

// ErrAlreadyExists is returned (wrapped) when creating an entry that already exists.
var ErrAlreadyExists = errors.New("already exists")

// ErrRejected is returned (wrapped) when the server refuses a value, e.g. a
// password that violates the password policy or a malformed attribute.
var ErrRejected = errors.New("rejected by server")

// ErrUnavailable is returned (wrapped) when the connection to the server is lost.
var ErrUnavailable = errors.New("LDAP server unavailable")

// groupDN builds the DN of a group, escaping the name so it cannot alter the DN structure.
func (c *Client) groupDN(name string) string {
	return fmt.Sprintf("cn=%s,%s", ldap.EscapeDN(name), c.cfg.GroupOU)
}

// wrapLDAPErr maps LDAP result codes onto the package's sentinel errors.
func wrapLDAPErr(msg string, err error) error {
	switch {
	case ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject):
		return fmt.Errorf("%s: %w", msg, ErrNotFound)
	case ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchAttribute):
		return fmt.Errorf("%s: %w", msg, ErrNotFound)
	case ldap.IsErrorWithCode(err, ldap.LDAPResultEntryAlreadyExists),
		ldap.IsErrorWithCode(err, ldap.LDAPResultAttributeOrValueExists):
		return fmt.Errorf("%s: %w", msg, ErrAlreadyExists)
	case ldap.IsErrorWithCode(err, ldap.LDAPResultConstraintViolation),
		ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidAttributeSyntax),
		ldap.IsErrorWithCode(err, ldap.LDAPResultUnwillingToPerform),
		ldap.IsErrorWithCode(err, ldap.LDAPResultObjectClassViolation),
		ldap.IsErrorWithCode(err, ldap.LDAPResultInvalidDNSyntax):
		return fmt.Errorf("%s: %w: %v", msg, ErrRejected, err)
	case ldap.IsErrorWithCode(err, ldap.ErrorNetwork),
		ldap.IsErrorWithCode(err, ldap.LDAPResultServerDown),
		ldap.IsErrorWithCode(err, ldap.LDAPResultUnavailable),
		ldap.IsErrorWithCode(err, ldap.LDAPResultBusy):
		return fmt.Errorf("%s: %w: %v", msg, ErrUnavailable, err)
	default:
		return fmt.Errorf("%s: %w", msg, err)
	}
}

type Client struct {
	conn *ldap.Conn
	cfg  *config.Config
}

func NewClient(cfg *config.Config, adminPass string) (*Client, error) {
	parsed, err := url.Parse(cfg.LDAPServer)
	if err != nil || parsed.Hostname() == "" {
		return nil, fmt.Errorf("invalid LDAP server URL %q: must include scheme (e.g. ldaps://host:636)", cfg.LDAPServer)
	}
	serverName := parsed.Hostname()

	conn, err := ldap.DialURL(cfg.LDAPServer, ldap.DialWithTLSConfig(&tls.Config{
		InsecureSkipVerify: false,
		ServerName:         serverName,
	}))
	if err != nil {
		return nil, fmt.Errorf("failed to connect to LDAP: %w", err)
	}

	if err := conn.Bind(cfg.AdminDN, adminPass); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to bind as admin: %w", err)
	}

	return &Client{conn: conn, cfg: cfg}, nil
}

func (c *Client) Close() {
	c.conn.Close()
}

// nextIDNumber finds the highest existing ID number in a search result and returns next available ID.
func (c *Client) nextIDNumber(searchBase, filter, attr string, floor int) (int, error) {
	req := ldap.NewSearchRequest(
		searchBase,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		filter,
		[]string{attr},
		nil,
	)

	result, err := c.conn.Search(req)
	if err != nil {
		return 0, fmt.Errorf("failed to search %s: %w", searchBase, err)
	}

	max := floor
	for _, entry := range result.Entries {
		if n, err := strconv.Atoi(entry.GetAttributeValue(attr)); err == nil && n > max {
			max = n
		}
	}

	return max + 1, nil
}

func (c *Client) GetNextUIDNumber() (int, error) {
	return c.nextIDNumber(c.cfg.PeopleOU, "(objectClass=posixAccount)", "uidNumber", c.cfg.MinUIDNumber)
}

func (c *Client) CreateUser(user types.User, uidNumber int) (string, error) {
	cn := fmt.Sprintf("%s %s", user.FirstName, user.LastName)
	dn := fmt.Sprintf("cn=%s,%s", ldap.EscapeDN(cn), c.cfg.PeopleOU)
	homeDir := fmt.Sprintf("/home/%s", user.UID)

	// The DN is based on the full name, so LDAP itself does not stop a second
	// account with the same uid: check explicitly.
	if _, err := c.findUserDN(user.UID); err == nil {
		return "", fmt.Errorf("user '%s': %w", user.UID, ErrAlreadyExists)
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}

	addReq := ldap.NewAddRequest(dn, nil)
	addReq.Attribute("objectClass", []string{"inetOrgPerson", "posixAccount", "top"})
	addReq.Attribute("cn", []string{cn})
	addReq.Attribute("sn", []string{user.LastName})
	addReq.Attribute("givenName", []string{user.FirstName})
	addReq.Attribute("uid", []string{user.UID})
	addReq.Attribute("uidNumber", []string{strconv.Itoa(uidNumber)})
	addReq.Attribute("gidNumber", []string{strconv.Itoa(user.GID)})
	addReq.Attribute("homeDirectory", []string{homeDir})
	addReq.Attribute("loginShell", []string{c.cfg.DefaultShell})
	addReq.Attribute("mail", []string{user.Email})

	if err := c.conn.Add(addReq); err != nil {
		if ldap.IsErrorWithCode(err, ldap.LDAPResultEntryAlreadyExists) {
			return "", fmt.Errorf("an entry named '%s' already exists (choose a different name or use a middle initial): %w", cn, ErrAlreadyExists)
		}
		return "", wrapLDAPErr(fmt.Sprintf("failed to create user '%s'", user.UID), err)
	}

	// Set the password through the Password Modify extended operation so slapd
	// stores it hashed (olcPasswordHash) instead of as a cleartext userPassword.
	if err := c.setPassword(dn, user.Password); err != nil {
		// Roll back the half-created entry so a retry does not hit "already exists".
		if delErr := c.conn.Del(ldap.NewDelRequest(dn, nil)); delErr != nil {
			return "", errors.Join(err, fmt.Errorf("rollback failed, remove %q manually: %w", dn, delErr))
		}
		return "", err
	}

	return dn, nil
}

func (c *Client) AddToGroup(uid, groupName string) error {
	groupDN := c.groupDN(groupName)

	searchReq := ldap.NewSearchRequest(
		groupDN,
		ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=posixGroup)",
		[]string{"memberUid"},
		nil,
	)

	result, err := c.conn.Search(searchReq)
	if err != nil {
		return wrapLDAPErr(fmt.Sprintf("group '%s'", groupName), err)
	}

	if len(result.Entries) > 0 {
		for _, member := range result.Entries[0].GetAttributeValues("memberUid") {
			if member == uid {
				return nil
			}
		}
	}

	modReq := ldap.NewModifyRequest(groupDN, nil)
	modReq.Add("memberUid", []string{uid})

	if err := c.conn.Modify(modReq); err != nil {
		return wrapLDAPErr(fmt.Sprintf("failed to add to group '%s'", groupName), err)
	}

	return nil
}

func (c *Client) RemoveFromGroup(uid, groupName string) error {
	groupDN := c.groupDN(groupName)

	modReq := ldap.NewModifyRequest(groupDN, nil)
	modReq.Delete("memberUid", []string{uid})

	if err := c.conn.Modify(modReq); err != nil {
		return wrapLDAPErr(fmt.Sprintf("failed to remove from group '%s'", groupName), err)
	}

	return nil
}

// findUserDN searches for a user by uid and returns their DN
func (c *Client) findUserDN(uid string) (string, error) {
	req := ldap.NewSearchRequest(
		c.cfg.PeopleOU,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		fmt.Sprintf("(uid=%s)", ldap.EscapeFilter(uid)),
		[]string{"dn"},
		nil,
	)

	result, err := c.conn.Search(req)
	if err != nil {
		return "", wrapLDAPErr(fmt.Sprintf("failed to search for user '%s'", uid), err)
	}

	if len(result.Entries) == 0 {
		return "", fmt.Errorf("user '%s': %w", uid, ErrNotFound)
	}

	return result.Entries[0].DN, nil
}

func (c *Client) ChangePassword(uid, newPassword string) error {
	dn, err := c.findUserDN(uid)
	if err != nil {
		return err
	}

	return c.setPassword(dn, newPassword)
}

// setPassword sets a user's password via the RFC 3062 Password Modify extended
// operation, which makes slapd hash it according to olcPasswordHash.
func (c *Client) setPassword(dn, newPassword string) error {
	if _, err := c.conn.PasswordModify(ldap.NewPasswordModifyRequest(dn, "", newPassword)); err != nil {
		return wrapLDAPErr("failed to set password", err)
	}
	return nil
}

func (c *Client) ChangeEmail(uid, newEmail string) error {
	dn, err := c.findUserDN(uid)
	if err != nil {
		return err
	}

	modReq := ldap.NewModifyRequest(dn, nil)
	modReq.Replace("mail", []string{newEmail})

	if err := c.conn.Modify(modReq); err != nil {
		return wrapLDAPErr("failed to change email", err)
	}

	return nil
}

func (c *Client) GetNextGIDNumber() (int, error) {
	return c.nextIDNumber(c.cfg.GroupOU, "(objectClass=posixGroup)", "gidNumber", c.cfg.MinGIDNumber)
}

func (c *Client) CreateGroup(name string, gid int) error {
	groupDN := c.groupDN(name)

	addReq := ldap.NewAddRequest(groupDN, nil)
	addReq.Attribute("objectClass", []string{"posixGroup"})
	addReq.Attribute("cn", []string{name})
	addReq.Attribute("gidNumber", []string{strconv.Itoa(gid)})

	if err := c.conn.Add(addReq); err != nil {
		return wrapLDAPErr(fmt.Sprintf("failed to create group '%s'", name), err)
	}

	return nil
}

func (c *Client) RemoveGroup(name string) error {
	groupDN := c.groupDN(name)

	delReq := ldap.NewDelRequest(groupDN, nil)

	if err := c.conn.Del(delReq); err != nil {
		return wrapLDAPErr(fmt.Sprintf("failed to remove group '%s'", name), err)
	}

	return nil
}

func (c *Client) QueryUser(uid string) (*types.UserDetails, error) {
	req := ldap.NewSearchRequest(
		c.cfg.PeopleOU,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		fmt.Sprintf("(uid=%s)", ldap.EscapeFilter(uid)),
		[]string{"dn", "uid", "givenName", "sn", "mail", "uidNumber", "gidNumber", "homeDirectory", "loginShell"},
		nil,
	)

	result, err := c.conn.Search(req)
	if err != nil {
		return nil, fmt.Errorf("failed to search for user '%s': %w", uid, err)
	}
	if len(result.Entries) == 0 {
		return nil, fmt.Errorf("user '%s': %w", uid, ErrNotFound)
	}

	e := result.Entries[0]
	uidNum, _ := strconv.Atoi(e.GetAttributeValue("uidNumber"))
	gidNum, _ := strconv.Atoi(e.GetAttributeValue("gidNumber"))

	// Find group memberships
	groupReq := ldap.NewSearchRequest(
		c.cfg.GroupOU,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		fmt.Sprintf("(memberUid=%s)", ldap.EscapeFilter(uid)),
		[]string{"cn"},
		nil,
	)
	groupResult, err := c.conn.Search(groupReq)
	if err != nil {
		return nil, fmt.Errorf("failed to search groups for user '%s': %w", uid, err)
	}
	var groups []string
	for _, g := range groupResult.Entries {
		groups = append(groups, g.GetAttributeValue("cn"))
	}

	return &types.UserDetails{
		DN:        e.DN,
		UID:       e.GetAttributeValue("uid"),
		FirstName: e.GetAttributeValue("givenName"),
		LastName:  e.GetAttributeValue("sn"),
		Email:     e.GetAttributeValue("mail"),
		UIDNumber: uidNum,
		GIDNumber: gidNum,
		HomeDir:   e.GetAttributeValue("homeDirectory"),
		Shell:     e.GetAttributeValue("loginShell"),
		Groups:    groups,
	}, nil
}

func (c *Client) DeleteUser(uid string) error {
	dn, err := c.findUserDN(uid)
	if err != nil {
		return err
	}

	if err := c.conn.Del(ldap.NewDelRequest(dn, nil)); err != nil {
		return wrapLDAPErr(fmt.Sprintf("failed to delete user '%s'", uid), err)
	}

	return nil
}

func (c *Client) ListUsers() ([]*types.UserDetails, error) {
	req := ldap.NewSearchRequest(
		c.cfg.PeopleOU,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=posixAccount)",
		[]string{"uid", "givenName", "sn", "mail", "uidNumber"},
		nil,
	)
	result, err := c.conn.Search(req)
	if err != nil {
		return nil, fmt.Errorf("failed to list users: %w", err)
	}

	var users []*types.UserDetails
	for _, e := range result.Entries {
		uidNum, _ := strconv.Atoi(e.GetAttributeValue("uidNumber"))
		users = append(users, &types.UserDetails{
			UID:       e.GetAttributeValue("uid"),
			FirstName: e.GetAttributeValue("givenName"),
			LastName:  e.GetAttributeValue("sn"),
			Email:     e.GetAttributeValue("mail"),
			UIDNumber: uidNum,
		})
	}
	return users, nil
}

func (c *Client) ListGroups() ([]*types.GroupDetails, error) {
	req := ldap.NewSearchRequest(
		c.cfg.GroupOU,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=posixGroup)",
		[]string{"cn", "gidNumber", "memberUid"},
		nil,
	)
	result, err := c.conn.Search(req)
	if err != nil {
		return nil, fmt.Errorf("failed to list groups: %w", err)
	}

	var groups []*types.GroupDetails
	for _, e := range result.Entries {
		gid, _ := strconv.Atoi(e.GetAttributeValue("gidNumber"))
		groups = append(groups, &types.GroupDetails{
			Name:    e.GetAttributeValue("cn"),
			GID:     gid,
			Members: e.GetAttributeValues("memberUid"),
		})
	}
	return groups, nil
}

func (c *Client) QueryGroup(name string) (*types.GroupDetails, error) {
	groupDN := c.groupDN(name)

	req := ldap.NewSearchRequest(
		groupDN,
		ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 0, false,
		"(objectClass=posixGroup)",
		[]string{"cn", "gidNumber", "memberUid"},
		nil,
	)

	result, err := c.conn.Search(req)
	if err != nil {
		return nil, wrapLDAPErr(fmt.Sprintf("group '%s'", name), err)
	}
	if len(result.Entries) == 0 {
		return nil, fmt.Errorf("group '%s': %w", name, ErrNotFound)
	}

	e := result.Entries[0]
	gid, _ := strconv.Atoi(e.GetAttributeValue("gidNumber"))

	return &types.GroupDetails{
		DN:      e.DN,
		Name:    e.GetAttributeValue("cn"),
		GID:     gid,
		Members: e.GetAttributeValues("memberUid"),
	}, nil
}
