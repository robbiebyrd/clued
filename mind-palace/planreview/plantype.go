package planreview

import "fmt"

// CheckPlanType returns an error unless a plan of this type can be reviewed:
// only a design ("dsgn"), or a draft of one ("drft").
func CheckPlanType(planType string) error {
	switch planType {
	case "dsgn", "drft":
		return nil
	}
	return fmt.Errorf("only a design can be reviewed (a plan of type dsgn or drft); this plan has the type %q", planType)
}
