package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

//go:embed plugins/peerfinch/skills/peerfinch/SKILL.md
var skillDocument []byte
var errSkill = errors.New("use skill status|install|update|remove [claude|codex] inside the intended host")
var errSkillBundle = errors.New("a references folder or link is present. Update or remove the entire skill with its original installer")
var errSkillExists = errors.New("there is a different PeerFinch skill here. No changes made")

// Exact digests of the official text skills. Never replace a fork,
// personal edits, a linked file, or a directory managed by a plugin host.
const skillV061 = "1dd8b25d67c1924db482c3e848d3542820841d181151155f8337578b865bc427"
const skillV060 = "e840a98665caab78e95f9d7ee440ee068421bfc6c90226ee7c6406f0b9d8dfa0"
const skillV059 = "cfa22e9cd94960f8119e892f4406c124e627e3b2b676a94d4c378f408827da8d"
const skillV058 = "8d36988848115f167b584fd734e488e54497dc94bb4d9a383d9418c0c422a310"
const skillV057 = "769986d9567f5f887763aa02dcf2a0bb987395a2f749914662df86a99dc7ccc4"
const skillV056 = "eaa43886bdca0f063256268f6c6998d49142dda2b033faf3e7c9584ca9462e08"
const skillV055 = "7627dcb8c78bf738b4976a68c4e4230884d25f1ed9fcf46372bd807c8e451534"
const skillV054 = "17bf77143ea3d15e3bb14ed32ca5ab56f70ad702fe9166644641ccabc25f34af"
const skillV053 = "e0a0cc215a0a10a1f5f0f126177f95c9b6cf9c12bffd225e9ce78a658d87578c"
const skillV052 = "ee114c564505344f2f1c8457bb9e05710806e0525fcef8bc8fec0acff0f7c9f7"
const skillV051 = "f5694e95926f02469dddc9a3b489190d12a19f0a5d5b07304c18b8c98c727221"
const skillV050 = "5712e2afd25b2926aa4591df582c6ffe3f375d9b9449cacd5a7b659c9996383e"
const skillV049 = "7a55412833ba8f88cc410ae5d73a98c7733301e2f86aa108408d5a2a548cd582"
const skillV048 = "a3996264870cb7527f8d1e261740a26b7be25470622077e8d0a7ee18bc8e8fc7"
const skillV047 = "6318204182d4d1812357aa2c3963c2eb2515ef4985ac2496e1db7c078fe271db"
const skillV046 = "ea65b6807bc31021158f31f12d4ebd025f0c272193dd74f80eebccd211c1b634"
const skillV045 = "5b58cff2011a839db084e6d688e9e5ff459450cec7153aee06b30eb0c819cde2"
const skillV044 = "c5c2d5b4eac0e8503206eedebe7bb537af9df14c28778ba951283bbad8db9b88"
const skillV043 = "43b4d5e8a891452ea5455cc333bf6c3ceea40e9b44b3a56748212d01a1732161"
const skillV042 = "a6c15eb3d7405982ae9081dd301d0f040615868e0eaffbe5a283359068046dc0"
const skillV041 = "dab1317fbbcfb729da0a7d48cab752d66bb5f8ac2b079bca5060b8a8d03157ad"
const skillV040 = "a31fb207fed17701653d610a78f5db533a854d11b6cc3799a344eb6185559430"
const skillV039 = "f2aa2ef8ebc2b1f7bb6ede640d319867521351f2043adf9f10dea96288461126"
const skillV038 = "79cbe262822370c016f937cec4f42875f45fde8b790debcf0668699ce541b322"
const skillV037 = "01c975d1c33c8dd689441b2f402fe54bdcc7accf1b21d44f838f62b3c86d384e"
const skillV036 = "231820861c26011edd05025ad98c72cbaef2a0b405622a541ee0a9b344b20725"
const skillV035 = "4ee3a379dd1723698eade4b12c109d0aafa705755e44aa7a0d666b9969615076"
const skillV034 = "d4e5a1ecee00b6f3aca93598bf42ecc8bc7ccdc5d589ebf45b76dc96146ba7c0"
const skillV033 = "a4aa33e482420c2b0336161287d68d16bcc3ef5a3d45580462119956292baae0"
const skillV032 = "763ca1737d778c70e5b28b225955ded7362d80a3f186a6e4e9f04213e79bf12b"
const skillV031 = "d3bc00821be3a9bc5c98516701d5bcb539a3a8ec109d9ebc6cd2f5478afbb90d"
const skillV0302 = "7eb66b83848f1d0f59e6b35f9408c17ab05ff79a86c376925d5267ab82d2c2b2"
const skillV029 = "f87f61a725c750f46fc3a3f0ec50e20f573757c78bd93c1173cabb69d4d5f44e"
const skillV030 = "8b3a835a73f61e680c528e6f56bb746e61ebf1a8308f9a4f3b45b9bf4f23de50"
const skillV0301 = "2be62dd4fac10f12b1747fd5bab3a83ac0aedf6c3b2836bba3b3afea5a42d602"
const skillV028 = "75128f97426cab9554124fdd9adadc43be913649c117b8ec614adaf35398e466"
const skillV027 = "c0f7dad6e824a4267032f88f51b74fd9640ec5f5829890715ded0ebe77042eea"
const skillV026 = "161a21d2019c0bc83707528f7703217140f5b44c2c8364b6af0fa613c3a9abbd"
const skillV025 = "e0993f97c584d5a51503ca0f6611caa19e7353a3c467131f4cb1a77e23d1a3c5"
const skillV024 = "42e63b094255fc2653fbb8cf2fff6bc5341a304a980db8847068efe9d12ba31f"
const skillV023 = "949cee7aa63051ac0677defb0887a0873e73633f425b7aa3831cc5950e4f8555"
const skillV022 = "955b1c03ebb126913df81f4e25a5f38b088eb6253bf6df0b80cf7fbbe14348a4"
const skillV021 = "26046781afad0e5f0ee969700cf47d71ca1abc9aad58a9f35c99900addb9e803"
const skillV020 = "458f95e2a0c69fc6cdd91e0381583732f081bf9d08cb282f7e2a788a49b46501"
const skillV019 = "ca41b82c7d4d2ee47eabca8778b23b1160a9606e59e6a1cc810dfbd02ca5ff8b"
const skillV018 = "90a585ac1529f0fec834ae48fc3e34a6d8b1ab084ac19764b20d36f4b9a184bc"
const skillV017 = "d214a54404e16842ecc5cab3bc312e3124e6c9cf8be284265d1d57f22e82a657"
const skillV016 = "5535c77ea592e739adeab12801957d80322e1edbe0b4a3cdacc9fc9687419d5f"
const skillV015 = "07ca8b49bbcf0bebecfc3543903468c605d06529751df193410adf1a91e38662"
const skillV014 = "fe527a8fbe597cbd841f2c7d4f32e0cf161cefe5f415b2105f3204487291375e"
const skillV013 = "d584678111e2264921aaf51858c7bef145cd16e14dcb011e67cdab7a9c4a3beb"
const skillV0123 = "06d3832633143cf8986bdbd4caff4ffd1af28a6ad7f15f8d286e3c18b5365894"
const skillV0122 = "ed06db02c1d0da1b43f07ad922587ac8bb7d092b161f3cd4dafb330af77bc01d"
const skillV0121 = "7555bad3a49eb184cd99c0382200f487997a565599fa68a0e4fcdeea2a1b023f"
const skillV012 = "9fb04446247a077822e2376f6c74677608e7b2290ca1e06b818004df1e610c76"
const skillV011 = "d8b93cac6d873526c7b7f3f79d7e3cd3c3f11c4913fa1442fdd1cdb1ebd0f6fb"
const skillV010 = "c9804275c9a47ac5f89265a6a0d9f9dad46c8b75e137aa5874cd324b264f3a07"
const skillV09 = "9672df718edc20fb514cabdbec7106eb7072d351a6e1657733834817d0b542aa"
const skillV08 = "882749285b3e0d99233cca329420cf5f1ccc7da39f3b3d0a5ec86a8f7590839f"
const skillV071 = "f0cd244f0649ef79bdda853a2e8d18229fd84181a5e82085f29a6db1c4b7329e"
const skillV07 = "bc80e4788839ae53838f159e20fd851e24cb14c7f4fa29f63bf31d6292ab4bcd"
const skillV06 = "7f3cca772547c64845244918cb4c4995e064af90f7985675c5c5ce7cbd17fcad"
const skillV05 = "a8972a3e5ddfb0749bff7868238788be653eebc87beb67937b0c4e9d6718761f"
const olderSkill = "114104746009e52cd1a812731a5c8015cc92e4b8e7106f4e5db0abb19f5244eb"

func skillState(path string) (string, error) {
	// A package manager may copy a skill or link it into another host. An
	// official entry document alone cannot establish ownership of a bundle.
	// Do not read the references or separate them from their entry point.
	if _, err := os.Lstat(filepath.Join(filepath.Dir(path), "references")); err == nil {
		return "bundled", nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return "different", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if bytes.Equal(data, skillDocument) {
		return "installed", nil
	}
	switch hash(data) {
	case olderSkill, skillV05, skillV06, skillV07, skillV071, skillV08, skillV09, skillV010, skillV011, skillV012, skillV0121, skillV0122, skillV0123, skillV013, skillV014, skillV015, skillV016, skillV017, skillV018, skillV019, skillV020, skillV021, skillV022, skillV023, skillV024, skillV025, skillV026, skillV027, skillV028, skillV029, skillV030, skillV0301, skillV0302, skillV031, skillV032, skillV033, skillV034, skillV035, skillV036, skillV037, skillV038, skillV039, skillV040, skillV041, skillV042, skillV043, skillV044, skillV045, skillV046, skillV047, skillV048, skillV049, skillV050, skillV051, skillV052, skillV053, skillV054, skillV055, skillV056, skillV057, skillV058, skillV059, skillV060, skillV061:
		return "older", nil
	}
	return "different", nil
}

func updateSkill(file string) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".peerfinch-skill-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(skillDocument); err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if state, e := skillState(file); e != nil || state != "older" {
		return errSkillExists
	}
	return os.Rename(f.Name(), file)
}

// A text-only skill. Never edit a workspace, shell profile, hook, startup
// command, host permissions, or another skill. Only remove the exact file
// installed by this version. A plugin installed by the host is host-managed.
func skillCommand(args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 2 || args[0] != "status" && args[0] != "install" && args[0] != "update" && args[0] != "remove" {
		return errSkill
	}
	var host string
	if len(args) == 2 {
		host = args[1]
	} else if t, err := detectChat(""); err == nil {
		host = t.Host
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return errSkill
	}
	var root string
	switch host {
	case "claude":
		root = os.Getenv("CLAUDE_CONFIG_DIR")
		if root == "" {
			root = filepath.Join(home, ".claude")
		}
	case "codex":
		root = filepath.Join(home, ".agents")
	default:
		return errSkill
	}
	if !filepath.IsAbs(root) {
		return errSkill
	}
	dir := filepath.Join(root, "skills", "peerfinch")
	file := filepath.Join(dir, "SKILL.md")
	for _, component := range []string{root, filepath.Dir(dir), dir} {
		info, e := os.Lstat(component)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errSkillExists
		}
	}
	state, err := skillState(file)
	if err != nil {
		return err
	}
	if state == "bundled" && args[0] != "status" {
		return errSkillBundle
	}
	if state == "older" && args[0] == "update" {
		if err := updateSkill(file); err != nil {
			return err
		}
		state = "installed"
	}
	if (state == "different" || state == "older") && args[0] != "status" {
		return errSkillExists
	}
	if args[0] == "install" && state == "missing" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		f, e := os.OpenFile(file, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(skillDocument)
		ce := f.Close()
		if e != nil || ce != nil {
			_ = os.Remove(file)
			return errors.New("cannot save the skill")
		}
		state = "installed"
	}
	if args[0] == "remove" && state == "installed" {
		if err := os.Remove(file); err != nil {
			return err
		}
		_ = os.Remove(dir)
		state = "missing"
	}
	return json.NewEncoder(out).Encode(map[string]string{"host": host, "skill": "peerfinch", "state": state})
}
