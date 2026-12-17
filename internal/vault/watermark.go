package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

const stateFileName = ".yui-state.json"

func (s *Store) GetWatermark(character, source string) (model.Watermark, error) {
	if err := validateCharacter(character); err != nil {
		return model.Watermark{}, err
	}
	if strings.TrimSpace(source) == "" {
		return model.Watermark{}, model.ErrInvalidInput
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		return model.Watermark{}, err
	}
	defer root.Close()
	state, err := loadWatermarkState(root)
	if err != nil {
		return model.Watermark{}, err
	}
	watermark, ok := state[source]
	if !ok {
		return model.Watermark{}, model.ErrNotFound
	}
	return watermark, nil
}

func (s *Store) SetWatermark(character string, watermark model.Watermark) (model.Watermark, error) {
	if err := validateCharacter(character); err != nil {
		return model.Watermark{}, err
	}
	unlock := s.lockCharacter(character)
	defer unlock()
	if strings.TrimSpace(watermark.Source) == "" {
		return model.Watermark{}, model.ErrInvalidInput
	}
	if watermark.UpdatedAt.IsZero() {
		watermark.UpdatedAt = time.Now().UTC()
	}
	if err := s.ensureCharacterDir(character); err != nil {
		return model.Watermark{}, err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		return model.Watermark{}, err
	}
	defer root.Close()
	state, err := loadWatermarkState(root)
	if err != nil {
		return model.Watermark{}, err
	}
	state[watermark.Source] = watermark
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return model.Watermark{}, err
	}
	data = append(data, '\n')
	if err := stageAndCommitWrites(root, []pendingWrite{{relPath: stateFileName, content: data}}); err != nil {
		return model.Watermark{}, err
	}
	return watermark, nil
}

func loadWatermarkState(root *os.Root) (map[string]model.Watermark, error) {
	state := make(map[string]model.Watermark)
	data, err := root.ReadFile(stateFileName)
	if err != nil {
		mapped := mapRootError(err)
		if errors.Is(mapped, os.ErrNotExist) {
			return state, nil
		}
		if errors.Is(mapped, model.ErrPathEscape) {
			return nil, model.ErrPathEscape
		}
		return nil, mapped
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return state, nil
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("%w: invalid watermark state", model.ErrInvalidInput)
	}
	if state == nil {
		state = make(map[string]model.Watermark)
	}
	return state, nil
}
