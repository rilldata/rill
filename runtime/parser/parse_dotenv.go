package parser

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// parseDotEnv parses the .env file at the given path and merges it with the existing env vars
func (p *Parser) parseDotEnv(ctx context.Context, path string) error {
	data, err := p.Repo.Get(ctx, path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	envMap, err := godotenv.Unmarshal(data)
	if err != nil {
		// godotenv's errors quote the rest of the file, which holds secrets, so only their kind is kept.
		switch {
		case strings.HasPrefix(err.Error(), "unexpected character"):
			return errors.New("invalid .env file: unexpected character in a variable name")
		case strings.HasPrefix(err.Error(), "unterminated quoted value"):
			return errors.New("invalid .env file: unterminated quoted value")
		default:
			return errors.New("invalid .env file")
		}
	}

	p.DotEnv[path] = envMap

	return nil
}
