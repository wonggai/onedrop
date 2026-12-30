package drop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// LearnBase captures the document the user is actually revising. An empty
// target means create, never an implicit overwrite of a model-selected ID.
func LearnBase(dropsDir, target string) ([]byte, error) {
	if target == "" {
		return nil, nil
	}
	if !kebabRe.MatchString(target) {
		return nil, fmt.Errorf("无效节点 ID %q", target)
	}
	dir := filepath.Join(dropsDir, target)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("找不到节点目录 %s", target)
	}
	path := filepath.Join(dir, "DROP.md")
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("找不到普通文件 %s", path)
	}
	return os.ReadFile(path)
}

type LearnProposal struct {
	Node          *Drop
	Before, After []byte
}

func PrepareLearn(dropsDir, target string, before, after []byte) (*LearnProposal, error) {
	fm, _, err := splitFrontmatter(after)
	if err != nil {
		return nil, err
	}
	var header map[string]any
	if err := yaml.Unmarshal(fm, &header); err != nil {
		return nil, err
	}
	id, _ := header["name"].(string)
	if !kebabRe.MatchString(id) {
		return nil, fmt.Errorf("请在 name 中提供有效的 kebab-case 节点 ID")
	}
	dir := filepath.Join(dropsDir, id)
	if target == "" {
		for key := range header {
			switch key {
			case "name", "title", "description", "permission":
			default:
				return nil, fmt.Errorf("新建学习节点只接受 name、title、description 和 permission: readonly，不能设置 %s", key)
			}
		}
		if _, ok := header["permission"]; !ok {
			after = bytes.Replace(bytes.TrimSpace(bytes.ReplaceAll(after, []byte("\r\n"), []byte("\n"))), []byte("---\n"), []byte("---\npermission: readonly # 只读执行\n"), 1)
			after = append(after, '\n')
		}
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			return nil, fmt.Errorf("目录 %s 已存在或不可用，更新请指定 --drop %s", dir, id)
		}
	} else {
		oldFM, _, err := splitFrontmatter(before)
		if err != nil || id != target || !bytes.Equal(oldFM, fm) {
			return nil, fmt.Errorf("更新只允许修改 %s 的正文，请保留原 YAML 头", target)
		}
	}
	d, _, errs := validateDropContent(dir, after)
	if len(errs) > 0 {
		return nil, fmt.Errorf("DROP.md 校验失败: %s", strings.Join(errs, "；"))
	}
	if target == "" {
		if !d.PermissionExplicit || d.Permission != "readonly" {
			return nil, fmt.Errorf("新建学习节点必须只读")
		}
		catalog, _ := LoadAll(dropsDir)
		if dup, why := FindDuplicateOrSimilar(catalog, id, d.Title); dup != nil {
			return nil, fmt.Errorf("%s，请复用或指定 --drop %s", why, dup.ID)
		}
	}
	return &LearnProposal{Node: d, Before: before, After: after}, nil
}

// The review ID binds both the base revision and the exact reviewed bytes.
func (p *LearnProposal) Token() string {
	sum := sha256.Sum256(p.Before)
	h := sha256.New()
	h.Write(sum[:])
	h.Write(p.After)
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func (p *LearnProposal) Stage(root string) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	return writeLearnFile(filepath.Join(root, p.Token()+".md"), p.After, 0600)
}

func ApplyLearn(root, dropsDir, token string) (*Drop, error) {
	if b, err := hex.DecodeString(token); err != nil || len(b) != 12 {
		return nil, fmt.Errorf("无效的提案 ID")
	}
	path := filepath.Join(root, token+".md")
	after, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取提案失败: %w", err)
	}
	node, err := ParseBytes("", "", "", after)
	if err != nil {
		return nil, err
	}
	target := ""
	var before []byte
	if (&LearnProposal{After: after}).Token() != token {
		target = node.Name
		before, err = LearnBase(dropsDir, target)
		if err != nil {
			return nil, err
		}
	}
	p, err := PrepareLearn(dropsDir, target, before, after)
	if err != nil {
		return nil, err
	}
	if p.Token() != token {
		return nil, fmt.Errorf("节点或提案已改变，请重新预览")
	}
	mode := os.FileMode(0600)
	if target == "" {
		if err := os.MkdirAll(dropsDir, 0755); err != nil {
			return nil, err
		}
		if err := os.Mkdir(p.Node.Dir, 0755); err != nil {
			return nil, err
		}
	} else {
		fi, err := os.Stat(p.Node.FilePath)
		if err != nil {
			return nil, err
		}
		mode = fi.Mode().Perm()
		if err := writeLearnFile(filepath.Join(root, token+".bak"), before, 0600); err != nil {
			return nil, err
		}
	}
	if err := writeLearnFile(p.Node.FilePath, after, mode); err != nil {
		if target == "" {
			_ = os.Remove(p.Node.Dir)
		}
		return nil, err
	}
	_ = os.Remove(path)
	return p.Node, nil
}

func writeLearnFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".learn-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
