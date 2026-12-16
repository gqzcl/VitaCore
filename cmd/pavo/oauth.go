package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/vitacore/vitacore/internal/config"
	"github.com/vitacore/vitacore/internal/oauth"
	"github.com/vitacore/vitacore/internal/store"
)

func newOAuthCmd(load func() config.Config) *cobra.Command {
	return &cobra.Command{Use: "oauth pin | list | revoke CLIENT_ID", Short: "为 MCP 生成一次性验证码、列出或撤销 OAuth 客户端", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		c := load()
		if c.OAuthIssuer == "" {
			return errors.New("请先配置 PAVO_OAUTH_ISSUER")
		}
		if e := oauth.Validate(c); e != nil {
			return e
		}
		ctx := cmd.Context()
		db, e := store.NewPool(ctx, c.DatabaseURL)
		if e != nil {
			return e
		}
		defer db.Close()
		switch args[0] {
		case "pin":
			if len(args) != 1 {
				return cmd.Usage()
			}
			p, e := oauth.IssuePIN(ctx, db, c)
			if e != nil {
				return e
			}
			fmt.Fprintln(cmd.OutOrStdout(), p)
		case "list":
			if len(args) != 1 {
				return cmd.Usage()
			}
			clients, e := oauth.Active(ctx, db, c)
			if e != nil {
				return e
			}
			return printJSON(clients)
		case "revoke":
			if len(args) != 2 {
				return errors.New("请指定 client_id")
			}
			ok, e := oauth.Revoke(ctx, db, c, args[1])
			if e != nil {
				return e
			}
			if !ok {
				return errors.New("未找到客户端")
			}
			fmt.Fprintln(cmd.OutOrStdout(), "已撤销该客户端及全部令牌")
		default:
			return cmd.Usage()
		}
		return nil
	}}
}
