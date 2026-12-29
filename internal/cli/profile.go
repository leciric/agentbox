package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// newProfileCmd is the account profiles: which AI accounts the projects that
// use one may use, and where their agents may run. The chats' profiles tool
// (mcp_profiles.go) does the same, and describes them the same way.
func newProfileCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "profile",
		Aliases: []string{"profiles"},
		Short:   "Account profiles: the AI accounts projects use, and the places their agents run",
		Long: `Projects take their AI accounts from an account profile, and the places their
agents may run: this computer, your other computers, and the pools of hubs. A
project can override either (agentbox project places, and its accounts in the
app). New projects get the default profile. agentbox places lists every place.`,
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:     "list",
			Aliases: []string{"ls"},
			Short:   "List the profiles, with their projects, accounts and places",
			Args:    cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				c, err := a.client(cmd)
				if err != nil {
					return err
				}
				profiles, err := c.AccountProfiles(cmd.Context())
				if err != nil {
					return err
				}
				_, _ = fmt.Fprint(cmd.OutOrStdout(), describeProfiles(profiles))
				return nil
			},
		},
		newProfileCreateCmd(a),
		profileCmd(a, "rename <profile> <new name>", "Rename a profile", "", cobra.ExactArgs(2),
			func(cmd *cobra.Command, c *api.Client, p api.AccountProfile, args []string) error {
				return updateProfile(cmd, c, p, api.UpdateAccountProfileRequest{Name: &args[0]})
			}),
		profileCmd(a, "delete <profile>", "Delete a profile; its projects move to the default one", "", cobra.ExactArgs(1),
			func(cmd *cobra.Command, c *api.Client, p api.AccountProfile, _ []string) error {
				if err := c.DeleteAccountProfile(cmd.Context(), p.ID); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deleted %s.%s\n", p.Name, movedToDefault(p))
				return nil
			}),
		profileCmd(a, "move <profile> <project>...", "Move projects to a profile", "", cobra.MinimumNArgs(2),
			func(cmd *cobra.Command, c *api.Client, p api.AccountProfile, args []string) error {
				if err := c.AssignAccountProfile(cmd.Context(), p.ID, args); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Moved %s to %s.\n", strings.Join(args, ", "), p.Name)
				return nil
			}),
		newProfileAccountsCmd(a),
		newProfilePlacesCmd(a),
	)
	return cmd
}

// profileCmd is a command on the profile its first argument names; run is
// given the arguments after it.
func profileCmd(a *app, use, short, long string, args cobra.PositionalArgs, run func(cmd *cobra.Command, c *api.Client, p api.AccountProfile, args []string) error) *cobra.Command {
	return &cobra.Command{
		Use: use, Short: short, Long: long, Args: args,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			profiles, err := c.AccountProfiles(cmd.Context())
			if err != nil {
				return err
			}
			p, err := profileNamed(profiles, args[0])
			if err != nil {
				return err
			}
			return run(cmd, c, p, args[1:])
		},
	}
}

func updateProfile(cmd *cobra.Command, c *api.Client, p api.AccountProfile, req api.UpdateAccountProfileRequest) error {
	out, err := c.UpdateAccountProfile(cmd.Context(), p.ID, req)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), describeProfile(out))
	return nil
}

func newProfileCreateCmd(a *app) *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Make a profile",
		Long: `Makes a profile that allows every AI account and every computer, and no pool;
or, with --from, a copy of another one.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			req := api.CreateAccountProfileRequest{Name: args[0]}
			if from != "" {
				profiles, err := c.AccountProfiles(cmd.Context())
				if err != nil {
					return err
				}
				p, err := profileNamed(profiles, from)
				if err != nil {
					return err
				}
				req.From = p.ID
			}
			p, err := c.CreateAccountProfile(cmd.Context(), req)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), describeProfile(p))
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "the profile to copy")
	return cmd
}

func newProfileAccountsCmd(a *app) *cobra.Command {
	var def string
	var only []string
	var every bool
	var cmd *cobra.Command
	cmd = profileCmd(a, "accounts <profile> <tool>", "Choose the accounts an AI tool may use in a profile, and its default",
		`Chooses which of a tool's accounts the profile's projects may use, and the one
their new agents and chat start on. The tool is claude, codex, cursor, gemini,
copilot, or opencode/<provider>. agentbox auth signs in to accounts.`,
		cobra.ExactArgs(2), func(_ *cobra.Command, c *api.Client, p api.AccountProfile, args []string) error {
			var setDefault *string
			var accounts *[]string
			if cmd.Flags().Changed("default") {
				setDefault = &def
			}
			if every {
				only = []string{}
			}
			if every || cmd.Flags().Changed("only") {
				accounts = &only
			}
			req, err := accountsRequest(p, args[0], setDefault, accounts)
			if err != nil {
				return err
			}
			return updateProfile(cmd, c, p, req)
		})
	f := cmd.Flags()
	f.StringVar(&def, "default", "", `the account new agents and chats start on, or "" for the machine's default`)
	f.StringSliceVar(&only, "only", nil, "the only accounts the tool may use, comma-separated")
	f.BoolVar(&every, "every", false, "let the tool use every account")
	cmd.MarkFlagsMutuallyExclusive("only", "every")
	return cmd
}

// placeFlags are the flags that change places, on a profile and a project.
type placeFlags struct {
	allow, disallow []string
	def             string
}

func (p *placeFlags) add(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringSliceVar(&p.allow, "allow", nil, `a place its agents may run, by id or name (agentbox places), or "computers" for every computer, later ones too; repeat it for several`)
	f.StringSliceVar(&p.disallow, "disallow", nil, "a place its agents may no longer run; those already there stay")
	f.StringVar(&p.def, "default", "", "the place new agents go to")
}

func (p *placeFlags) changed(cmd *cobra.Command) bool {
	return cmd.Flags().Changed("allow") || cmd.Flags().Changed("disallow") || cmd.Flags().Changed("default")
}

func (p *placeFlags) request(cmd *cobra.Command, c *api.Client, have api.ProfilePlaces) (api.UpdateProfilePlaces, error) {
	var def *string
	if cmd.Flags().Changed("default") {
		def = &p.def
	}
	return placesRequest(cmd.Context(), c, have, p.allow, p.disallow, def)
}

const placesHelp = `Places are this computer (local), your other computers (machine:<id>, or their
names) and the pools of hubs (pool:<name>). An agent asked for anywhere else is
refused. Agents already running stay where they are.`

func newProfilePlacesCmd(a *app) *cobra.Command {
	var flags placeFlags
	cmd := profileCmd(a, "places <profile>", "Show or choose the places a profile's projects may run agents",
		"Shows or changes where the agents of a profile's projects may run, and where new\nones go by default. "+placesHelp,
		cobra.ExactArgs(1), func(cmd *cobra.Command, c *api.Client, p api.AccountProfile, _ []string) error {
			if !flags.changed(cmd) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Name, describeProfilePlaces(p.Places))
				return nil
			}
			req, err := flags.request(cmd, c, p.Places)
			if err != nil {
				return err
			}
			out, err := c.UpdateAccountProfile(cmd.Context(), p.ID, api.UpdateAccountProfileRequest{Places: &req})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", out.Name, describeProfilePlaces(out.Places))
			return nil
		})
	flags.add(cmd)
	return cmd
}

// newProjectPlacesCmd shows or changes the places of one project, which
// follows its profile until it is given its own.
func newProjectPlacesCmd(a *app) *cobra.Command {
	var flags placeFlags
	var follow bool
	cmd := &cobra.Command{
		Use:   "places <project>",
		Short: "Show or choose the places this project's agents may run",
		Long: `Shows or changes where a project's agents may run, and where new ones go by
default. A project follows its profile (agentbox profile places) until it
chooses for itself; --follow-profile follows it again. ` + placesHelp,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			projects, err := c.Projects(cmd.Context())
			if err != nil {
				return err
			}
			for _, p := range projects {
				if !p.Is(args[0]) {
					continue
				}
				switch {
				case follow && flags.changed(cmd):
					return errors.New("--follow-profile takes no other change")
				case follow:
					no := false
					p, err = c.UpdateProject(cmd.Context(), p.Name, api.UpdateProjectRequest{Places: &api.UpdateProjectPlaces{OwnAllowed: &no, OwnDefault: &no}})
				case flags.changed(cmd):
					var req api.UpdateProfilePlaces
					if req, err = flags.request(cmd, c, api.ProfilePlaces{AllComputers: p.Places.AllComputers, Allowed: p.Places.Allowed, Default: p.Places.Default, AccountPools: p.Places.AccountPools}); err == nil {
						p, err = c.UpdateProject(cmd.Context(), p.Name, api.UpdateProjectRequest{Places: &api.UpdateProjectPlaces{AllComputers: req.AllComputers, Allowed: req.Allowed, Default: req.Default}})
					}
				}
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", p.Called(), describeProjectPlaces(p))
				return nil
			}
			return fmt.Errorf("no project named %q", args[0])
		},
	}
	flags.add(cmd)
	cmd.Flags().BoolVar(&follow, "follow-profile", false, "take the places from the project's profile again")
	return cmd
}

// describeProjectPlaces is a project's places and which of them are its own.
func describeProjectPlaces(p api.Project) string {
	s := describeProfilePlaces(api.ProfilePlaces{AllComputers: p.Places.AllComputers, Allowed: p.Places.Allowed, Default: p.Places.Default, AccountPools: p.Places.AccountPools})
	switch {
	case p.Places.OwnAllowed && p.Places.OwnDefault:
		s += " (its own choice)"
	case p.Places.OwnAllowed:
		s += " (its own places; the default is its profile " + p.AccountProfileName + "'s)"
	case p.Places.OwnDefault:
		s += " (its own default; the places are its profile " + p.AccountProfileName + "'s)"
	default:
		s += " (its profile " + p.AccountProfileName + "'s)"
	}
	if p.Places.Problem != "" {
		s += "\n  " + p.Places.Problem
	}
	return s
}

// newPlacesCmd lists every place agents can run.
func newPlacesCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "places",
		Short: "List everywhere agents can run: your computers, and hubs with their pools",
		Long: `Lists this computer, your other computers (on AgentBox Connect or a hub) and
your hubs with their pools: whether each is on, how busy it is and which
profiles may use it. Choose with agentbox profile places.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			places, err := c.Places(cmd.Context())
			if err != nil {
				return err
			}
			_, _ = fmt.Fprint(cmd.OutOrStdout(), describePlaces(places))
			return nil
		},
	}
}
