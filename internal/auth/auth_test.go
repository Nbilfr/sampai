package auth

import "testing"

func TestPassword(t *testing.T) {
	h := HashPassword("kuda-besi-42")
	if !CheckPassword(h, "kuda-besi-42") {
		t.Error("right password rejected")
	}
	for _, c := range [][2]string{{h, "kuda-besi-43"}, {"", "tidak dipakai"}, {"rusak", "x"}, {"$argon2id$v=19$m=1,t=1,p=1$x", "x"}} {
		if CheckPassword(c[0], c[1]) {
			t.Errorf("accepted %v", c)
		}
	}
	if h == HashPassword("kuda-besi-42") {
		t.Error("salt is not random")
	}
}

func TestRoles(t *testing.T) {
	if !Owner.AtLeast(Admin) || Viewer.AtLeast(Developer) || Role("raja").AtLeast(Viewer) || Role("").Valid() {
		t.Error("role order is wrong")
	}
}
