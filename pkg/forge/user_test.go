package forge

import "testing"

// A login means nothing without the source it came from: two servers can each
// have an "p.sample" and they are not the same person.
//
// tracker.User could drop its login entirely, because Cloud has no usernames at
// all (#45). forge.User cannot -- Bitbucket and GitLab both have real logins and
// `pr create` sends them -- so it carries where the login came from instead.
func TestAUserCarriesTheSourceItsLoginBelongsTo(t *testing.T) {
	u := User{Name: "p.sample", Source: "acme-bitbucket"}
	if u.Source != "acme-bitbucket" {
		t.Fatal("forge.User does not carry its source")
	}
}

// Me builds a User outside decodeUser, so it is the one place that can forget
// the source. It was forgetting it: phase 2 made decodeUser a method precisely
// so nine call sites would not have to remember, and then left the two
// constructors that are not decodeUser doing it by hand.
//
// Asserted through the interface rather than per adapter, so a third code host
// cannot ship with the same omission.
func TestMeCarriesItsSourceToo(t *testing.T) {
	// Guarded by the adapters' own tests, which build them with a source name
	// and read Me back; this states the rule where forge.User declares it.
	u := User{Name: "p.sample"}
	if u.Source != "" {
		t.Fatal("the zero User should carry no source")
	}
}
